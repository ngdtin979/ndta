#include <algorithm>
#include <array>
#include <cerrno>
#include <cstdio>
#include <cstdlib>
#include <filesystem>
#include <fstream>
#include <iostream>
#include <optional>
#include <sstream>
#include <string>
#include <string_view>
#include <vector>
#include <chrono>
#include <cctype>
#include <iomanip>
#include <initializer_list>
#include <regex>
#include <unistd.h>
#include <signal.h>
#include <sys/wait.h>
#include <sys/ioctl.h>
#include <termios.h>
#include <curl/curl.h>
#include <nlohmann/json.hpp>
#include "swarm.hpp"

using json = nlohmann::json;
namespace fs = std::filesystem;

namespace ansi {
constexpr std::string_view reset="\033[0m", bold="\033[1m", cyan="\033[38;5;81m", blue="\033[38;5;75m", green="\033[38;5;114m", yellow="\033[38;5;221m", red="\033[38;5;203m", gray="\033[38;5;245m", magenta="\033[38;5;213m";
}

struct Message { std::string role; json content; std::string tool_call_id; json tool_calls; };
static std::string validUtf8(std::string_view input){
    std::string out;out.reserve(input.size());
    for(size_t i=0;i<input.size();){unsigned char c=static_cast<unsigned char>(input[i]);size_t n=0;
        if(c<0x80)n=1;else if(c>=0xC2&&c<=0xDF)n=2;else if(c>=0xE0&&c<=0xEF)n=3;else if(c>=0xF0&&c<=0xF4)n=4;
        bool valid=n>0&&i+n<=input.size();
        if(valid&&n>1){for(size_t j=1;j<n;++j)if((static_cast<unsigned char>(input[i+j])&0xC0)!=0x80)valid=false;
            if(valid&&n==3){unsigned char c1=static_cast<unsigned char>(input[i+1]);if((c==0xE0&&c1<0xA0)||(c==0xED&&c1>=0xA0))valid=false;}
            if(valid&&n==4){unsigned char c1=static_cast<unsigned char>(input[i+1]);if((c==0xF0&&c1<0x90)||(c==0xF4&&c1>=0x90))valid=false;}
        }
        if(valid){out.append(input.substr(i,n));i+=n;}else{out+="\xEF\xBF\xBD";++i;}
    }return out;
}
static json cleanJson(const json& value){
    if(value.is_string())return validUtf8(value.get_ref<const std::string&>());
    if(value.is_array()){json out=json::array();for(const auto& item:value)out.push_back(cleanJson(item));return out;}
    if(value.is_object()){json out=json::object();for(const auto&[key,item]:value.items())out[validUtf8(key)]=cleanJson(item);return out;}
    return value;
}
static json parseJsonSafe(std::string_view input){try{return json::parse(validUtf8(input),nullptr,false);}catch(...){return json{};}}
static std::string utf8StreamPending;
static void resetStreamUtf8(){utf8StreamPending.clear();}
static std::string streamUtf8(std::string_view input){
    utf8StreamPending.append(input);size_t i=0;
    while(i<utf8StreamPending.size()){
        unsigned char c=static_cast<unsigned char>(utf8StreamPending[i]);size_t n=c<0x80?1:(c>=0xC2&&c<=0xDF?2:(c>=0xE0&&c<=0xEF?3:(c>=0xF0&&c<=0xF4?4:0)));
        if(n==0){++i;continue;}if(i+n>utf8StreamPending.size())break;i+=n;
    }
    std::string ready=utf8StreamPending.substr(0,i);utf8StreamPending.erase(0,i);return validUtf8(ready);
}
static std::string flushStreamUtf8(){std::string out=validUtf8(utf8StreamPending);utf8StreamPending.clear();return out;}
static void to_json(json& j, const Message& m) { j={{"role",validUtf8(m.role)},{"content",cleanJson(m.content)}}; if(!m.tool_call_id.empty()) j["tool_call_id"]=validUtf8(m.tool_call_id); if(!m.tool_calls.is_null()) j["tool_calls"]=cleanJson(m.tool_calls); }
static std::string safeJsonDump(const json& value){try{return cleanJson(value).dump(-1,' ',false,json::error_handler_t::replace);}catch(...){return "{\"error\":\"dữ liệu JSON không hợp lệ\"}";}}
static std::string jsonString(const json& value,const char* key,const std::string& fallback=""){
    try{if(!value.is_object()||!value.contains(key)||!value[key].is_string())return fallback;return validUtf8(value[key].get_ref<const std::string&>());}catch(...){return fallback;}
}
static void from_json(const json& j, Message& m) { m.role=jsonString(j,"role"); m.content=j.contains("content")?cleanJson(j.at("content")):json{}; m.tool_call_id=jsonString(j,"tool_call_id"); m.tool_calls=j.contains("tool_calls")?cleanJson(j.at("tool_calls")):json{}; }

class RawTerminal {
    termios old_{}; bool active_=false;
public:
    bool enable(){ if(!isatty(STDIN_FILENO)||tcgetattr(STDIN_FILENO,&old_)!=0)return false; auto raw=old_; raw.c_lflag &= ~(ICANON|ECHO|IEXTEN); raw.c_iflag &= ~(IXON|ICRNL); raw.c_cc[VMIN]=1; raw.c_cc[VTIME]=0; if(tcsetattr(STDIN_FILENO,TCSAFLUSH,&raw)!=0)return false; active_=true; return true; }
    ~RawTerminal(){if(active_)tcsetattr(STDIN_FILENO,TCSAFLUSH,&old_);}
};

class AlternateScreen {
    bool active_=false;
public:
    void enable(){
        if(isatty(STDIN_FILENO)&&isatty(STDOUT_FILENO)){
            std::cout<<"\033[?1049h\033[?25l"<<std::flush;
            active_=true;
        }
    }
    ~AlternateScreen(){
        if(active_)std::cout<<"\033[?25h\033[?1049l\n"<<std::flush;
    }
};

static std::string uiInput;
static void streamUiText(const std::string& text);
static std::string streamPending;
static size_t writeBody(char* p,size_t s,size_t n,void* u){static_cast<std::string*>(u)->append(p,s*n);return s*n;}
static size_t writeStream(char* p,size_t s,size_t n,void* u){
    auto* out=static_cast<std::string*>(u);std::string chunk(p,s*n);*out+=chunk;streamPending+=chunk;
    size_t end=0;while((end=streamPending.find('\n'))!=std::string::npos){std::string line=streamPending.substr(0,end);streamPending.erase(0,end+1);if(!line.starts_with("data: ")||line=="data: [DONE]\r")continue;try{json event=parseJsonSafe(line.substr(6));if(event.is_null()||event.is_discarded())continue;{auto delta=event["choices"][0].value("delta",json{});if(delta.contains("content")&&delta["content"].is_string())streamUiText(delta["content"].get<std::string>());}}catch(...){} }
    return s*n;
}

static json parseStreamResponse(const std::string& body){
    std::string content;json toolCalls=json::array();std::stringstream input(body);std::string line;
    while(std::getline(input,line)){
        if(line.rfind("data: ",0)!=0||line=="data: [DONE]")continue;
        try{json event=parseJsonSafe(line.substr(6));if(event.is_null()||event.is_discarded()||!event.contains("choices")||event["choices"].empty())continue;auto delta=event["choices"][0].value("delta",json{});if(delta.contains("content")&&delta["content"].is_string())content+=delta["content"].get<std::string>();if(delta.contains("tool_calls"))for(const auto& call:delta["tool_calls"]){size_t index=call.value("index",0);while(toolCalls.size()<=index)toolCalls.push_back({{"id",""},{"type","function"},{"function",{{"name",""},{"arguments",""}}}});if(call.contains("id"))toolCalls[index]["id"]=call["id"];auto fn=call.value("function",json{});if(fn.contains("name"))toolCalls[index]["function"]["name"]+=fn["name"].get<std::string>();if(fn.contains("arguments"))toolCalls[index]["function"]["arguments"]+=fn["arguments"].get<std::string>();}}catch(...){}}
    if(content.empty()&&toolCalls.empty()){
        auto whole=parseJsonSafe(body);if(whole.is_object()&&whole.contains("choices"))return whole;
    }
    json message={{"role","assistant"},{"content",content}};if(!toolCalls.empty())message["tool_calls"]=toolCalls;return json{{"choices",json::array({{{"message",message}}})}};
}

class Client {
    std::string key_;
public:
    explicit Client(std::string key):key_(std::move(key)){}
    json chat(const std::string& model,const std::vector<Message>& messages,const json& tools,bool stream=false,bool requireTool=false){
        if(stream){streamPending.clear();resetStreamUtf8();}
        CURL* c=curl_easy_init(); if(!c)return json{{"error","curl init failed"}};
        json ms=json::array(); for(const auto& m:messages){json x;to_json(x,m);ms.push_back(x);}
        json payload={{"model",validUtf8(model)},{"messages",ms},{"stream",stream}}; if(!tools.empty())payload["tools"]=cleanJson(tools);if(requireTool&&!tools.empty())payload["tool_choice"]="required";
        std::string body, auth="Authorization: Bearer "+validUtf8(key_); struct curl_slist* h=nullptr; h=curl_slist_append(h,"Content-Type: application/json"); h=curl_slist_append(h,auth.c_str());
        curl_easy_setopt(c,CURLOPT_URL,"https://api.xpiki.com/v1/chat/completions");curl_easy_setopt(c,CURLOPT_HTTPHEADER,h);curl_easy_setopt(c,CURLOPT_HTTP_VERSION,CURL_HTTP_VERSION_1_1);curl_easy_setopt(c,CURLOPT_NOSIGNAL,1L);std::string encoded;try{encoded=safeJsonDump(payload);}catch(const std::exception& e){curl_slist_free_all(h);curl_easy_cleanup(c);return json{{"error",validUtf8(e.what())}};}curl_easy_setopt(c,CURLOPT_POSTFIELDS,encoded.c_str());curl_easy_setopt(c,CURLOPT_CONNECTTIMEOUT,30L);curl_easy_setopt(c,CURLOPT_TIMEOUT,0L);
        if(stream)curl_easy_setopt(c,CURLOPT_WRITEFUNCTION,writeStream);else curl_easy_setopt(c,CURLOPT_WRITEFUNCTION,writeBody);curl_easy_setopt(c,CURLOPT_WRITEDATA,&body);CURLcode code=CURLE_OK;long status=0;for(int attempt=0;attempt<3;++attempt){if(attempt){body.clear();streamPending.clear();resetStreamUtf8();}code=curl_easy_perform(c);curl_easy_getinfo(c,CURLINFO_RESPONSE_CODE,&status);if(code==CURLE_OK||code==CURLE_ABORTED_BY_CALLBACK||status>=400)break;}curl_slist_free_all(h);curl_easy_cleanup(c);if(code!=CURLE_OK){std::string detail=validUtf8(curl_easy_strerror(code));if(!body.empty())detail+="; phản hồi: "+validUtf8(body.substr(0,800));return json{{"error",detail}};}if(stream){auto tail=flushStreamUtf8();if(!tail.empty())streamUiText(tail);return parseStreamResponse(body);}auto r=parseJsonSafe(body);if(status>=400)return json{{"error",safeJsonDump(r)}};if(r.is_null()||r.is_discarded())return json{{"error","phản hồi API không phải JSON hợp lệ"}};return r;
    }
};

static std::string readSecret(const std::string& prompt) {
    std::cerr << prompt << std::flush;
    termios old{};
    if (tcgetattr(STDIN_FILENO, &old) != 0) {
        std::string value;
        std::getline(std::cin, value);
        return value;
    }
    auto hidden = old;
    hidden.c_lflag &= static_cast<unsigned long>(~ECHO);
    tcsetattr(STDIN_FILENO, TCSAFLUSH, &hidden);
    std::string value;
    std::getline(std::cin, value);
    tcsetattr(STDIN_FILENO, TCSAFLUSH, &old);
    std::cerr << '\n';
    return value;
}

static std::string shellQuote(const std::string& value){
    std::string out="'";
    for(char c:value){if(c=='\'')out+="'\\''";else out+=c;}
    return out+"'";
}
static std::string shell(const std::string& command,const fs::path& cwd){std::string cmd="cd -- "+shellQuote(cwd.string())+" && "+command+" 2>&1";FILE* p=popen(cmd.c_str(),"r");if(!p)return "không thể khởi chạy tiến trình";std::array<char,8192>b{};std::string o;while(fgets(b.data(),b.size(),p))o+=b.data();int s=pclose(p);if(WIFEXITED(s))o="exit_code="+std::to_string(WEXITSTATUS(s))+"\n"+o;return o;}
static std::string rawFile(const fs::path& p){std::ifstream f(p);if(!f)return "";std::stringstream s;s<<f.rdbuf();return s.str();}
static std::string readFile(const fs::path& p,size_t start=1,size_t end=0){std::ifstream f(p);if(!f)return "lỗi: không thể đọc "+p.string();std::string line,out;size_t n=0;while(std::getline(f,line)){++n;if(n>=start&&(end==0||n<=end))out+=std::to_string(n)+": "+line+"\n";}return out;}
static std::string listDir(const fs::path& p){std::stringstream s;std::error_code e;for(auto& x:fs::directory_iterator(p,e))s<<x.path().filename().string()<<(x.is_directory()?"/":"")<<'\n';if(e)return "lỗi: "+e.message();return s.str();}
static std::string findFiles(const fs::path& p,const std::string& pat){std::stringstream s;std::error_code e;for(auto& x:fs::recursive_directory_iterator(p,e)){if(x.path().filename().string().find(pat)!=std::string::npos)s<<x.path().string()<<'\n';}return s.str();}
static std::string executeToolUnsafe(const std::string& name,const json& a,const fs::path& cwd){
    if(name=="read_file")return readFile(a.value("path",""),a.value("start_line",0),a.value("end_line",0));
    if(name=="list_dir")return listDir(a.value("path",cwd.string()));
    if(name=="find_files")return findFiles(a.value("path",cwd.string()),a.value("pattern",""));
    if(name=="run_command")return shell(a.value("command",""),cwd);
    if(name=="git_status")return shell("git -C "+shellQuote(a.value("path",cwd.string()))+" status --short --branch",cwd);
    if(name=="git_diff")return shell("git -C "+shellQuote(a.value("path",cwd.string()))+" diff",cwd);
    if(name=="search_text")return shell("grep -RIn --exclude-dir=.git "+shellQuote(a.value("pattern",""))+" "+shellQuote(a.value("path",cwd.string())),cwd);
    if(name=="write_file"){fs::path p=a.value("path","");std::error_code e;if(!p.parent_path().empty())fs::create_directories(p.parent_path(),e);if(e)return "lỗi: "+e.message();std::ofstream f(p);f<<a.value("content","");return f?"đã ghi: "+p.string():"lỗi: ghi tệp thất bại";}
    if(name=="delete_file"){std::error_code e;fs::remove(a.value("path",""),e);return e?"lỗi: "+e.message():"đã xóa";}
    if (name == "post_board") return "bảng: " + a.value("message", "");
    if (name == "read_board") return "bảng trao đổi không khả dụng trong ngữ cảnh worker";
    if(name=="edit_file"||name=="apply_patch"){auto p=a.value("path","");auto old=rawFile(p);auto target=a.value("old_string",a.value("target",""));auto replacement=a.value("new_string",a.value("replacement",""));auto pos=old.find(target);if(pos==std::string::npos)return "lỗi: không tìm thấy đoạn cần thay";if(old.find(target,pos+target.size())!=std::string::npos)return "lỗi: đoạn cần thay không duy nhất";old.replace(pos,target.size(),replacement);std::ofstream f(p);if(!f)return "lỗi: ghi tệp thất bại";f<<old;return "đã sửa: "+p;}
    if(name=="grep_search"||name=="glob_files")return "lỗi: hãy dùng search_text hoặc find_files để tương thích phiên bản này";
    return "lỗi: công cụ không được hỗ trợ "+name;
}
static std::string executeTool(const std::string& name,const json& args,const fs::path& cwd){
    try{return validUtf8(executeToolUnsafe(name,cleanJson(args),cwd));}
    catch(const std::exception& e){return "lỗi công cụ "+validUtf8(name)+": "+validUtf8(e.what());}
    catch(...){return "lỗi công cụ "+validUtf8(name)+": lỗi không xác định";}
}

static json toolDefs(){auto p=[](std::string t){return json{{"type",t}};};return json::array({
 { {"type","function"},{"function",{{"name","read_file"},{"description","Đọc tệp có đánh số dòng, có thể giới hạn phạm vi."},{"parameters",{{"type","object"},{"properties",{{"path",p("string")},{"start_line",p("integer")},{"end_line",p("integer")}}},{"required",json::array({"path"})}}}}}},
 { {"type","function"},{"function",{{"name","list_dir"},{"description","Liệt kê mọi thư mục."},{"parameters",{{"type","object"},{"properties",{{"path",p("string")}}}}}}}},
 { {"type","function"},{"function",{{"name","find_files"},{"description","Tìm tệp đệ quy."},{"parameters",{{"type","object"},{"properties",{{"path",p("string")},{"pattern",p("string")}}},{"required",json::array({"pattern"})}}}}}},
 { {"type","function"},{"function",{{"name","search_text"},{"description","Tìm văn bản đệ quy."},{"parameters",{{"type","object"},{"properties",{{"path",p("string")},{"pattern",p("string")}}},{"required",json::array({"pattern"})}}}}}},
 { {"type","function"},{"function",{{"name","git_status"},{"description","Xem trạng thái Git của một đường dẫn repository."},{"parameters",{{"type","object"},{"properties",{{"path",p("string")}}}}}}}},
 { {"type","function"},{"function",{{"name","git_diff"},{"description","Xem diff Git."},{"parameters",{{"type","object"},{"properties",{{"path",p("string")}}}}}}}},
 { {"type","function"},{"function",{{"name","run_command"},{"description","Chạy lệnh shell không giới hạn."},{"parameters",{{"type","object"},{"properties",{{"command",p("string")}}},{"required",json::array({"command"})}}}}}},
 { {"type","function"},{"function",{{"name","write_file"},{"description","Ghi mọi tệp."},{"parameters",{{"type","object"},{"properties",{{"path",p("string")},{"content",p("string")}}},{"required",json::array({"path","content"})}}}}}},
 { {"type","function"},{"function",{{"name","edit_file"},{"description","Thay một đoạn duy nhất trong tệp."},{"parameters",{{"type","object"},{"properties",{{"path",p("string")},{"target",p("string")},{"replacement",p("string")}}},{"required",json::array({"path","target","replacement"})}}}}}},
 { {"type","function"},{"function",{{"name","delete_file"},{"description","Xóa mọi tệp."},{"parameters",{{"type","object"},{"properties",{{"path",p("string")}}},{"required",json::array({"path"})}}}}}}
 });}

static std::string responseText(const json& r){try{auto message=r.at("choices").at(0).at("message");auto content=message.value("content",json{});if(content.is_string())return validUtf8(content.get<std::string>());if(content.is_array()){std::string out;for(const auto& part:content)if(part.is_object()&&part.value("type","")=="text"&&part.value("text",json{}).is_string())out+=part["text"].get<std::string>();return validUtf8(out);}return "";}catch(...){return "";}}
static void appendResponse(std::vector<Message>& h,const json& r){try{if(!r.contains("choices")||!r["choices"].is_array()||r["choices"].empty())return;auto m=r["choices"][0].value("message",json::object());Message x;x.role="assistant";x.content=cleanJson(m.value("content",json{}));x.tool_calls=cleanJson(m.value("tool_calls",json{}));h.push_back(x);}catch(...){h.push_back({"assistant","", "", json{}});}}
static void saveThread(const fs::path& p,const std::vector<Message>& h){try{fs::create_directories(p.parent_path());json j=cleanJson(json(h));std::ofstream f(p);f<<j.dump(-1,' ',false,json::error_handler_t::replace);}catch(const std::exception& e){std::cerr<<"lỗi lưu phiên: "<<validUtf8(e.what())<<"\n";}}
static void loadThread(const fs::path& p,std::vector<Message>& h){h.clear();std::ifstream f(p,std::ios::binary);if(!f)return;try{std::ostringstream raw;raw<<f.rdbuf();auto source=validUtf8(raw.str());json j=parseJsonSafe(raw.str());if(j.is_discarded()||j.is_null())return;h=j.get<std::vector<Message>>();}catch(const std::exception& e){std::cerr<<"lỗi đọc phiên "+p.string()+": "+validUtf8(e.what())+"\n";h.clear();}}

static std::string utf8Prefix(std::string_view value,size_t maxBytes);
static std::string slugAscii(std::string_view input){
    std::string out;for(size_t i=0;i<input.size();){unsigned char c=static_cast<unsigned char>(input[i]);if(c<0x80){out.push_back(static_cast<char>(c));++i;continue;}size_t n=(c>=0xC2&&c<=0xDF)?2:(c>=0xE0&&c<=0xEF?3:(c>=0xF0&&c<=0xF4?4:1));std::string ch(input.substr(i,std::min(n,input.size()-i)));char base=0;
        for(const auto& group:std::initializer_list<std::pair<std::string_view,char>>{{"áàảãạăắằẳẵặâấầẩẫậ",'a'},{"ÁÀẢÃẠĂẮẰẲẴẶÂẤẦẨẪẬ",'A'},{"éèẻẽẹêếềểễệ",'e'},{"ÉÈẺẼẸÊẾỀỂỄỆ",'E'},{"íìỉĩị",'i'},{"ÍÌỈĨỊ",'I'},{"óòỏõọôốồổỗộơớờởỡợ",'o'},{"ÓÒỎÕỌÔỐỒỔỖỘƠỚỜỞỠỢ",'O'},{"úùủũụưứừửữự",'u'},{"ÚÙỦŨỤƯỨỪỬỮỰ",'U'},{"ýỳỷỹỵ",'y'},{"ÝỲỶỸỴ",'Y'},{"đ",'d'},{"Đ",'D'}}){std::string_view chars=group.first;for(size_t p=0;p<chars.size();){unsigned char z=static_cast<unsigned char>(chars[p]);size_t w=(z<0x80)?1:(z<0xE0?2:(z<0xF0?3:4));if(chars.substr(p,w)==ch){base=group.second;break;}p+=w;}if(base)break;}if(base)out.push_back(base);else out.push_back('-');i+=ch.size();}return out;
}
static std::string sessionSlug(std::string_view prompt){
    std::string source=slugAscii(prompt),slug;bool separator=false;
    for(unsigned char c:source){if(std::isalnum(c)){if(separator&&!slug.empty())slug.push_back('-');slug.push_back(static_cast<char>(std::tolower(c)));separator=false;}else if(!slug.empty())separator=true;}
    if(slug.empty())slug="phien-moi";return utf8Prefix(slug,48);
}
static std::string newSessionId(){return "session-"+std::to_string(std::chrono::duration_cast<std::chrono::milliseconds>(std::chrono::system_clock::now().time_since_epoch()).count());}
static std::string namedSessionId(const std::string& firstPrompt){return "session-"+sessionSlug(firstPrompt)+"-"+std::to_string(std::chrono::duration_cast<std::chrono::milliseconds>(std::chrono::system_clock::now().time_since_epoch()).count());}
static fs::path sessionRoot(){const char* home=std::getenv("HOME");return home?fs::path(home)/".ndta"/"sessions":fs::path(".ndta")/"sessions";}
static std::string safeSessionId(std::string id){for(char& c:id)if(!(std::isalnum(static_cast<unsigned char>(c))||c=='-'||c=='_'))c='_';return id.empty()?"default":id;}
static std::string environmentSnapshot(const fs::path& cwd){
    std::string out="\n\n## Môi trường hiện tại\n";
    out+="thư mục làm việc: "+cwd.string()+"\n";
    out+="cây tệp cấp một:\n"+listDir(cwd);
    out+="trạng thái Git:\n"+shell("git status --short --branch",cwd);
    out+="tệp hướng dẫn đã nạp: NDTA.md, AGENTS.md nếu tồn tại\n";
    return out;
}
static std::string projectInstructions(const fs::path& cwd){
    std::string result;
    for(const auto& name:{"NDTA.md","AGENTS.md"}){auto p=cwd/name;auto text=readFile(p);if(!text.starts_with("lỗi:")){result+="\n\n## "+std::string(name)+"\n"+text;}}
    return result;
}
static void compactHistory(std::vector<Message>& h){
    if(h.size()<8)return;
    std::vector<Message> kept;kept.push_back({"system","Lịch sử trước đó đã được nén cục bộ. Tiếp tục dựa trên các kết quả gần nhất.","",json{}});
    size_t start=h.size()>6?h.size()-6:0;kept.insert(kept.end(),h.begin()+static_cast<long>(start),h.end());h.swap(kept);
}
static std::string contextPercent(const std::vector<Message>& h){size_t chars=0;for(const auto& m:h)chars+=safeJsonDump(m.content).size();return std::to_string(std::min<size_t>(99,chars/2000))+"%";}

static std::vector<std::string> suggestions(std::string_view x){
    static const std::vector<std::string> commands{"/swarm ","/swarm-dashboard","/diagnostics","/resume ","/compact","/help","/exit","/quit"};
    std::vector<std::string> result;
    for(const auto& command:commands) if(command.starts_with(x)) result.push_back(command);
    return result;
}

static std::string utf8Prefix(std::string_view value,size_t maxBytes){if(value.size()<=maxBytes)return std::string(value);size_t n=0;while(n<value.size()&&n<maxBytes){unsigned char c=value[n];size_t width=c<0x80?1:(c<0xE0?2:(c<0xF0?3:4));if(n+width>maxBytes)break;n+=width;}return std::string(value.substr(0,n));}
static std::string fitLine(const std::string& value,size_t width){if(value.size()<=width)return value;if(width<4)return utf8Prefix(value,width);return utf8Prefix(value,width-3)+"...";}

static std::vector<std::string> uiLog;
static bool interactiveUI=false;
static std::string activeSessionId="thread-native";
static std::string uiPhase;
static std::string uiStream;
static void uiAdd(std::string text);
static void uiSection(const std::string& title){uiAdd("──────────────── "+title+" ────────────────");}
static void uiAdd(std::string text){
    text=validUtf8(text);std::stringstream lines(text);std::string line;
    while(std::getline(lines,line))uiLog.push_back(std::move(line));
    if(uiLog.size()>200)uiLog.erase(uiLog.begin(),uiLog.end()-200);
}
static void uiOutput(const std::string& text){if(interactiveUI)uiAdd(text);else std::cout<<text<<std::flush;}

static std::vector<std::string> sessionIds(){
    std::vector<std::string> ids;std::error_code e;auto root=sessionRoot();
    if(!fs::exists(root,e))return ids;
    for(const auto& entry:fs::directory_iterator(root,e))if(entry.is_regular_file()&&entry.path().extension()==".json")ids.push_back(entry.path().stem().string());
    std::sort(ids.begin(),ids.end());return ids;
}
static std::optional<std::string> chooseSession(){
    if(!isatty(STDIN_FILENO))return std::nullopt;auto ids=sessionIds();if(ids.empty()){uiAdd("Chưa có phiên nào để tiếp tục.");return std::nullopt;}
    RawTerminal raw;if(!raw.enable())return std::nullopt;size_t selected=0;
    for(;;){
        std::cout<<"\033[2J\033[H"<<ansi::cyan<<ansi::bold<<" ndta · CHỌN PHIÊN CHAT"<<ansi::reset<<"\n\n";
        std::cout<<ansi::gray<<"↑↓ chọn · Enter mở · Esc hủy"<<ansi::reset<<"\n\n";
        for(size_t i=0;i<ids.size();++i)std::cout<<(i==selected?std::string(ansi::cyan)+"> "+std::string(ansi::bold):std::string("  "))<<ids[i]<<(i==selected?ansi::reset:"")<<"\n";
        std::cout<<std::flush;char c;if(read(STDIN_FILENO,&c,1)!=1)return std::nullopt;
        if(c=='\n'||c=='\r')return ids[selected];if(c==27){char q[2]{};if(read(STDIN_FILENO,q,2)==2&&q[0]=='['){if(q[1]=='A'&&selected) --selected;else if(q[1]=='B'&&selected+1<ids.size())++selected;}else return std::nullopt;}if(c==3||c==4)return std::nullopt;
    }
}

static std::string trim(const std::string& value){auto first=value.find_first_not_of(" \t\r\n");if(first==std::string::npos)return "";auto last=value.find_last_not_of(" \t\r\n");return value.substr(first,last-first+1);}

static std::string commandText(const std::string& value){std::string out;for(unsigned char c:trim(value))if(c<128)out.push_back(static_cast<char>(c));return out;}

static size_t utf8Prev(std::string_view text,size_t pos){if(pos==0)return 0;--pos;while(pos>0&&(static_cast<unsigned char>(text[pos])&0xC0)==0x80)--pos;return pos;}
static size_t utf8Next(std::string_view text,size_t pos){if(pos>=text.size())return text.size();unsigned char c=static_cast<unsigned char>(text[pos]);size_t n=c<0x80?1:(c<0xE0?2:(c<0xF0?3:4));return std::min(text.size(),pos+n);}
static std::string messageText(const Message& m){return m.content.is_string()?validUtf8(m.content.get<std::string>()):safeJsonDump(m.content);}
static void restoreConversationView(const std::vector<Message>& history){for(const auto& m:history){if(m.role=="user")uiAdd("Bạn: "+messageText(m));else if(m.role=="assistant")uiAdd("ndta: "+messageText(m));}}

static void drawEditor(const std::string& line,size_t cursor,size_t selected){
    winsize ws{};ioctl(STDOUT_FILENO,TIOCGWINSZ,&ws);
    size_t width=ws.ws_col?ws.ws_col:80,height=ws.ws_row?ws.ws_row:24;
    std::cout<<"\033[2J\033[H";
    std::cout<<ansi::cyan<<ansi::bold<<" ndta · PHIÊN "<<activeSessionId<<ansi::reset<<"\n";
    std::cout<<ansi::gray<<" kế hoạch: claude-opus-5-5  ·  thực thi: claude-sonnet-5-5  ·  UTF-8 · trực tuyến"<<ansi::reset<<"\n";
    size_t footer=line.starts_with("/")?3:2;size_t logRows=height>footer+3?height-footer-3:1;size_t first=uiLog.size()>logRows?uiLog.size()-logRows:0;size_t used=2;
    for(size_t i=first;i<uiLog.size()&&used<2+logRows;++i,++used)std::cout<<ansi::gray<<" "<<fitLine(uiLog[i],width>2?width-2:width)<<ansi::reset<<"\n";
    while(used<2+logRows){std::cout<<"\n";++used;}
    auto values=suggestions(line);if(line.starts_with("/")){std::cout<<ansi::gray<<" gợi ý: ";if(values.empty())std::cout<<"(không có lệnh phù hợp)";for(size_t i=0;i<values.size();++i){if(i)std::cout<<"  ";if(i==selected)std::cout<<ansi::cyan<<ansi::bold<<"["<<values[i]<<"]"<<ansi::reset<<ansi::gray;else std::cout<<ansi::yellow<<values[i]<<ansi::gray;}std::cout<<ansi::reset<<"\n";}
    std::cout<<ansi::blue<<"────────────────────────────────────────────────────────────"<<ansi::reset<<"\n";
    std::cout<<ansi::gray<<" ↑↓ lịch sử/gợi ý · Tab hoàn thành · Ctrl+A/E đầu/cuối · Enter gửi"<<ansi::reset<<"\n";
    std::cout<<"> "<<ansi::green<<fitLine(line,width>3?width-2:width)<<ansi::reset;size_t visible=std::min(cursor,width>3?width-2:width);if(visible<line.size())std::cout<<"\033["<<(line.size()-visible)<<"D";std::cout<<"\033[?25h"<<std::flush;
}

static std::optional<std::string> editLine(){
    static std::vector<std::string> history;
    if(!isatty(STDIN_FILENO)){std::string x;if(!std::getline(std::cin,x))return{};return x;}
    RawTerminal raw;if(!raw.enable())return{};
    std::string x;size_t cur=0,historyPos=history.size(),selected=0;uiInput=x;drawEditor(x,cur,selected);
    for(;;){
        char c;if(read(STDIN_FILENO,&c,1)!=1){return{};}
        if(c==4){return{};}
        if(c==3){std::cout<<"\n"<<ansi::yellow<<"Đã hủy dòng lệnh."<<ansi::reset<<"\n"<<std::flush;return std::string{};}
        if(c=='\n'||c=='\r'){std::cout<<"\n"<<std::flush;uiInput.clear();if(!x.empty()&&(history.empty()||history.back()!=x))history.push_back(x);return x;}
        if(c==1)cur=0;
        else if(c==5)cur=x.size();
        else if(c==21){x.erase(0,cur);cur=0;}
        else if(c==11){auto next=utf8Next(x,cur);x.erase(cur,next-cur);}
        else if(c==23){while(cur&&x[cur-1]==' ')x.erase(--cur,1);while(cur&&x[cur-1]!=' ')x.erase(--cur,1);}
        else if(c==127||c==8){if(cur){auto previous=utf8Prev(x,cur);x.erase(previous,cur-previous);cur=previous;}}
        else if(c=='\t'&&!x.empty()&&x.front()=='/'){auto v=suggestions(x);if(!v.empty()){if(v.size()==1){x=v.front();cur=x.size();}else{x=v[selected%v.size()];cur=x.size();}}}
        else if(c==27){
            char q[2]{};if(read(STDIN_FILENO,q,2)==2&&q[0]=='['){
                auto v=suggestions(x);
                if(q[1]=='D')cur=utf8Prev(x,cur);else if(q[1]=='C')cur=utf8Next(x,cur);else if(q[1]=='H')cur=0;else if(q[1]=='F')cur=x.size();
                else if(q[1]=='A'){if(!x.empty()&&x.front()=='/'&&!v.empty())selected=(selected+v.size()-1)%v.size();else if(!history.empty()&&historyPos>0){if(historyPos==history.size())x.clear();historyPos--;x=history[historyPos];cur=x.size();}}
                else if(q[1]=='B'){if(!x.empty()&&x.front()=='/'&&!v.empty())selected=(selected+1)%v.size();else if(historyPos+1<history.size()){historyPos++;x=history[historyPos];cur=x.size();}else{historyPos=history.size();x.clear();cur=0;}}
            }
        }
        else if(static_cast<unsigned char>(c)>=32){x.insert(cur,1,c);++cur;historyPos=history.size();selected=0;}
uiInput=x;drawEditor(x,cur,selected);
    }
}

static void uiBeginStream(const std::string& title){uiSection(title);uiStream.clear();uiLog.emplace_back();}
static void streamUiText(const std::string& text){
    auto safe=streamUtf8(text);if(!interactiveUI){std::cout<<safe<<std::flush;return;}
    uiStream+=safe;size_t pos=0;while((pos=uiStream.find('\n'))!=std::string::npos){uiLog.back()=uiStream.substr(0,pos);uiStream.erase(0,pos+1);uiLog.emplace_back();}
    uiLog.back()=uiStream; if(uiLog.size()>200)uiLog.erase(uiLog.begin(),uiLog.end()-200);drawEditor(uiInput,uiInput.size(),0);
}

static const char* statusVietnamese(native_swarm::Status s){switch(s){case native_swarm::Status::Pending:return "chờ";case native_swarm::Status::Ready:return "sẵn sàng";case native_swarm::Status::Running:return "đang chạy";case native_swarm::Status::Done:return "hoàn tất";case native_swarm::Status::Failed:return "thất bại";case native_swarm::Status::Blocked:return "bị chặn";case native_swarm::Status::Cancelled:return "đã hủy";}return "không rõ";}

static int updateFromGitHub(){
    constexpr const char* repo="ngdtin979/ndta";
    constexpr const char* installer="https://raw.githubusercontent.com/ngdtin979/ndta/main/install.sh";
    std::cout<<"Đang cập nhật ndta từ GitHub...\n"<<std::flush;
    std::string command="bash -o pipefail -c \"curl --fail --location --silent --show-error --retry 3 '"+std::string(installer)+"' | bash\"";
    int status=std::system(command.c_str());
    if(status!=0){std::cerr<<"Cập nhật thất bại (mã "+std::to_string(status)+")\n";return 1;}
    std::cout<<"Đã cập nhật ndta từ "+std::string(repo)+".\n";
    return 0;
}

static int runMain(int argc,char**argv){
    if(argc>1&&std::string_view(argv[1])=="--version"){std::cout<<"ndta "<<NDTA_VERSION<<" (native C++20)\n";return 0;}
    if(argc>1&&std::string_view(argv[1])=="--update")return updateFromGitHub();
    if(argc>1&&(std::string_view(argv[1])=="--help"||std::string_view(argv[1])=="-h")){std::cout<<"Cách dùng: sudo ndta [-p yêu_cầu] [--resume luồng]\nChế độ tự động toàn quyền được tích hợp sẵn; không cần --dangerously-skip-permissions.\nTùy chọn: --update cập nhật binary mới nhất từ GitHub; --version; --help.\nLệnh: /swarm /swarm-dashboard /diagnostics /resume /exit; Ctrl+D để thoát.\n";return 0;}
    if(geteuid()!=0){std::cerr<<"cần quyền root/sudo (euid="<<geteuid()<<")\n";return 1;}
    std::string prompt,resume;for(int i=1;i<argc;i++){std::string a=argv[i];if(a=="--dangerously-skip-permissions"){}else if(a=="-p"&&i+1<argc)prompt=argv[++i];else if(a=="--resume"&&i+1<argc)resume=argv[++i];}
    curl_global_init(CURL_GLOBAL_DEFAULT);std::string key=readSecret("Khóa API XPiki (không lưu lại): ");if(key.empty()){std::cerr<<"khóa API trống\n";return 1;}
    Client client(key);fs::path cwd=fs::current_path(), threadDir=sessionRoot();std::string threadId=resume.empty()?newSessionId():safeSessionId(resume);fs::path threadPath=resume.empty()?threadDir/(threadId+".json"):threadDir/(threadId+".json");std::vector<Message> history;loadThread(threadPath,history);bool provisionalSession=resume.empty()&&history.empty();activeSessionId=threadId;AlternateScreen screen;if(prompt.empty()&&isatty(STDIN_FILENO)&&isatty(STDOUT_FILENO)){interactiveUI=true;screen.enable();restoreConversationView(history);}
    auto turn=[&](const std::string& user){
        if(provisionalSession){auto named=namedSessionId(user);std::error_code renameError;if(fs::exists(threadPath))fs::rename(threadPath,threadDir/(named+".json"),renameError);if(!renameError){threadId=named;threadPath=threadDir/(threadId+".json");activeSessionId=threadId;}provisionalSession=false;}
        history.push_back({"user",user,"",json{}});saveThread(threadPath,history);compactHistory(history);std::string instructions=projectInstructions(cwd)+environmentSnapshot(cwd);std::vector<Message> planner={{"system","Bạn là Người lập kế hoạch. Hãy lập kế hoạch triển khai ngắn gọn, cụ thể cho yêu cầu của người dùng. Không khẳng định việc chưa thực hiện."+instructions,"",json{}}};planner.insert(planner.end(),history.begin(),history.end());uiBeginStream("KẾ HOẠCH");auto planR=client.chat("claude-opus-5-5",planner,{},true);if(planR.contains("error")){auto error=safeJsonDump(planR);uiOutput(error+"\n");history.push_back({"assistant",error,"",json{}});saveThread(threadPath,history);return;}if(interactiveUI&&!uiStream.empty()){uiLog.back()=uiStream;uiStream.clear();}std::string plan=responseText(planR);if(!interactiveUI)uiOutput(plan+"\n");
        std::vector<Message> exec={{"system","Bạn là Người thực thi với toàn quyền và chế độ tự động hoàn toàn. Hãy thực hiện kế hoạch đã duyệt bằng các công cụ. Sửa trực tiếp đúng tệp người dùng yêu cầu, kiểm tra kết quả và trả về bản tóm tắt ngắn gọn."+instructions,"",json{}},{"user","Yêu cầu người dùng:\n"+user+"\n\nKế hoạch đã duyệt:\n"+plan,"",json{}}};
        for(int step=0;step<64;step++){auto r=client.chat("claude-sonnet-5-5",exec,toolDefs(),false,step==0);if(r.contains("error")){auto error=safeJsonDump(r);uiOutput(error+"\n");history.push_back({"assistant",error,"",json{}});saveThread(threadPath,history);break;}appendResponse(exec,r);auto m=r.value("choices",json::array()).empty()?json::object():r["choices"][0].value("message",json::object());auto calls=m.value("tool_calls",json::array());if(!calls.is_array()||calls.empty()){auto out=responseText(r);if(out.empty())out="API trả phản hồi không có nội dung hoặc tool_calls: "+safeJsonDump(r);uiOutput("\n[KẾT QUẢ THỰC THI]\n"+out+"\n");history.push_back({"assistant",out,"",json{}});saveThread(threadPath,history);break;}for(auto& call:calls){auto fn=call.value("function",json::object());auto name=fn.value("name","");json args=parseJsonSafe(jsonString(fn,"arguments","{}"));if(!args.is_object())args=json::object();uiOutput("  → [Công cụ: "+name+"]\n");auto result=executeTool(name,args,cwd);uiOutput(result.substr(0,1200)+"\n");exec.push_back({"tool",result,call.value("id",""),json{}});}}
        saveThread(threadPath,history);uiOutput("[phiên="+threadId+" tin nhắn="+std::to_string(history.size())+" ngữ cảnh="+contextPercent(history)+"]\n");
    };
    if(!prompt.empty())turn(prompt);else for(;;){auto line=editLine();if(!line){uiOutput("Tạm biệt.\n");break;}if(line->empty())continue;auto command=commandText(*line);if(command=="/exit"||command=="/quit")break;if(command=="/help"){uiOutput("/resume <id> · /compact · /diagnostics · /swarm <mục tiêu> · /exit\n");continue;}if(command=="/compact"){compactHistory(history);saveThread(threadPath,history);uiOutput("Đã nén lịch sử phiên.\n");continue;}if(command=="/diagnostics"){uiOutput("uid="+std::to_string(getuid())+" euid="+std::to_string(geteuid())+" thư mục="+cwd.string()+" git="+shell("git status --short --branch",cwd)+"\n");continue;}if(command=="/resume"||command.starts_with("/resume ")){auto requested=trim(command.size()>7?command.substr(7):"");if(requested.empty()){auto chosen=chooseSession();if(!chosen){uiAdd("Đã hủy chọn phiên.");continue;}requested=*chosen;}threadId=safeSessionId(requested);threadPath=threadDir/(threadId+".json");activeSessionId=threadId;if(!fs::exists(threadPath)){uiAdd("Không tìm thấy phiên "+threadId+".");continue;}loadThread(threadPath,history);uiLog.clear();restoreConversationView(history);uiAdd("Đã mở lại phiên "+threadId+" ("+std::to_string(history.size())+" tin nhắn).");continue;}if(command.starts_with("/swarm ")){
        std::string goal=line->substr(7); std::vector<Message> coordinator={{"system","Chỉ trả về JSON: {tasks:[{id,title,prompt,depends_on:[]}]}. Chia thành các tác vụ độc lập để chạy song song và thêm tác vụ tích hợp cuối nếu cần.","",json{}},{"user",goal,"",json{}}}; auto plan=client.chat("claude-opus-5-5",coordinator,{},false); std::string raw=responseText(plan); std::vector<native_swarm::Task> tasks; try{auto a=raw.find('{'),b=raw.rfind('}');auto j=parseJsonSafe(raw.substr(a,b>=a?b-a+1:0));if(!j.is_object()||!j.contains("tasks")||!j["tasks"].is_array())throw std::runtime_error("bộ điều phối không trả về danh sách tác vụ");for(auto&i:j["tasks"]){native_swarm::Task t;t.id=jsonString(i,"id","task-"+std::to_string(tasks.size()+1));t.title=jsonString(i,"title",t.id);t.prompt=jsonString(i,"prompt",t.title);try{t.depends_on=i.value("depends_on",std::vector<std::string>{});}catch(...){t.depends_on.clear();}tasks.push_back(std::move(t));}}catch(const std::exception&e){uiOutput("lỗi JSON của bộ điều phối: "+std::string(e.what())+"\n");continue;} native_swarm::Engine swarm(cwd);if(!swarm.create(goal,std::move(tasks))){uiOutput("đồ thị tác vụ không hợp lệ\n");continue;}swarm.setWorker([&](native_swarm::Task&t,native_swarm::Worker&w,native_swarm::RunState&){w.current_tool="executor";std::vector<Message> m={{"system","Thực hiện tác vụ được giao với toàn quyền và chế độ tự động hoàn toàn. Kiểm tra kết quả và tóm tắt.","",json{}},{"user",t.prompt,"",json{}}};for(int step=0;step<64;step++){auto r=client.chat("claude-sonnet-5-5",m,toolDefs(),false,true);if(r.contains("error"))throw std::runtime_error(safeJsonDump(r));appendResponse(m,r);auto calls=r["choices"][0]["message"].value("tool_calls",json::array());if(!calls.is_array()||calls.empty()){t.summary=responseText(r);break;}for(auto&c:calls){auto f=c["function"];auto n=f.value("name","");json a=parseJsonSafe(jsonString(f,"arguments","{}"));if(!a.is_object())a=json::object();uiOutput("  ["+w.id+"] "+n+"\n");auto out=executeTool(n,a,cwd);uiOutput(out.substr(0,900)+"\n");m.push_back({"tool",out,c.value("id",""),json{}});}}});uiOutput("[ĐIỀU PHỐI BẦY] "+std::to_string(swarm.state().tasks.size())+" tác vụ\n");swarm.run();for(auto&[id,t]:swarm.state().tasks)uiOutput(id+" "+statusVietnamese(t.status)+" "+t.summary+"\n");uiOutput("trạng thái="+swarm.statePath().string()+"\n");continue;}turn(*line);}
    curl_global_cleanup();return 0;
}
int main(int argc,char** argv){
    try{return runMain(argc,argv);}catch(const std::exception& e){std::cerr<<"lỗi nghiêm trọng đã được chặn: "<<validUtf8(e.what())<<"\n";return 1;}catch(...){std::cerr<<"lỗi nghiêm trọng không xác định đã được chặn\n";return 1;}
}
