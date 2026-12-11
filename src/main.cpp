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
static void to_json(json& j, const Message& m) { j={{"role",m.role},{"content",m.content}}; if(!m.tool_call_id.empty()) j["tool_call_id"]=m.tool_call_id; if(!m.tool_calls.is_null()) j["tool_calls"]=m.tool_calls; }
static void from_json(const json& j, Message& m) { m.role=j.value("role",""); m.content=j.value("content",json{}); m.tool_call_id=j.value("tool_call_id",""); m.tool_calls=j.value("tool_calls",json{}); }

class RawTerminal {
    termios old_{}; bool active_=false;
public:
    bool enable(){ if(!isatty(STDIN_FILENO)||tcgetattr(STDIN_FILENO,&old_)!=0)return false; auto raw=old_; raw.c_lflag &= ~(ICANON|ECHO|IEXTEN); raw.c_iflag &= ~(IXON|ICRNL); raw.c_cc[VMIN]=1; raw.c_cc[VTIME]=0; if(tcsetattr(STDIN_FILENO,TCSAFLUSH,&raw)!=0)return false; active_=true; return true; }
    ~RawTerminal(){if(active_)tcsetattr(STDIN_FILENO,TCSAFLUSH,&old_);}
};

static size_t writeBody(char* p,size_t s,size_t n,void* u){static_cast<std::string*>(u)->append(p,s*n);return s*n;}
static size_t writeStream(char* p,size_t s,size_t n,void* u){
    auto* out=static_cast<std::string*>(u); std::string chunk(p,s*n); *out+=chunk; std::stringstream ss(chunk); std::string line;
    while(std::getline(ss,line)) if(line.rfind("data: ",0)==0 && line!="data: [DONE]") { try { auto j=json::parse(line.substr(6)); if(j.contains("choices")&&!j["choices"].empty()){auto d=j["choices"][0].value("delta",json{}); if(d.contains("content")&&d["content"].is_string()) std::cout<<d["content"].get<std::string>()<<std::flush;} } catch(...){} }
    return s*n;
}

class Client {
    std::string key_;
public:
    explicit Client(std::string key):key_(std::move(key)){}
    json chat(const std::string& model,const std::vector<Message>& messages,const json& tools,bool stream=false){
        CURL* c=curl_easy_init(); if(!c)return json{{"error","curl init failed"}};
        json ms=json::array(); for(const auto& m:messages){json x;to_json(x,m);ms.push_back(x);}
        json payload={{"model",model},{"messages",ms},{"stream",stream}}; if(!tools.empty())payload["tools"]=tools;
        std::string body, auth="Authorization: Bearer "+key_; struct curl_slist* h=nullptr; h=curl_slist_append(h,"Content-Type: application/json"); h=curl_slist_append(h,auth.c_str());
        curl_easy_setopt(c,CURLOPT_URL,"https://api.xpiki.com/v1/chat/completions"); curl_easy_setopt(c,CURLOPT_HTTPHEADER,h); auto encoded=payload.dump(); curl_easy_setopt(c,CURLOPT_POSTFIELDS,encoded.c_str()); curl_easy_setopt(c,CURLOPT_CONNECTTIMEOUT,30L); curl_easy_setopt(c,CURLOPT_TIMEOUT,0L);
        if(stream)curl_easy_setopt(c,CURLOPT_WRITEFUNCTION,writeStream);else curl_easy_setopt(c,CURLOPT_WRITEFUNCTION,writeBody); curl_easy_setopt(c,CURLOPT_WRITEDATA,&body); auto code=curl_easy_perform(c); long status=0;curl_easy_getinfo(c,CURLINFO_RESPONSE_CODE,&status);curl_slist_free_all(h);curl_easy_cleanup(c); if(code!=CURLE_OK)return json{{"error",curl_easy_strerror(code)}}; try{auto r=json::parse(body); if(status>=400)return json{{"error",r.dump()}}; return r;}catch(...){return json{{"error",body}};}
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

static std::string shell(const std::string& command,const fs::path& cwd){std::string cmd="cd -- "+std::string("'")+cwd.string()+"' && "+command+" 2>&1";FILE* p=popen(cmd.c_str(),"r");if(!p)return "process start failed";std::array<char,8192>b{};std::string o;while(fgets(b.data(),b.size(),p))o+=b.data();int s=pclose(p);if(WIFEXITED(s))o="exit_code="+std::to_string(WEXITSTATUS(s))+"\n"+o;return o;}
static std::string readFile(const fs::path& p){std::ifstream f(p);if(!f)return "error: cannot read "+p.string();std::stringstream s;s<<f.rdbuf();return s.str();}
static std::string listDir(const fs::path& p){std::stringstream s;std::error_code e;for(auto& x:fs::directory_iterator(p,e))s<<x.path().filename().string()<<(x.is_directory()?"/":"")<<'\n';if(e)return "error: "+e.message();return s.str();}
static std::string findFiles(const fs::path& p,const std::string& pat){std::stringstream s;std::error_code e;for(auto& x:fs::recursive_directory_iterator(p,e)){if(x.path().filename().string().find(pat)!=std::string::npos)s<<x.path().string()<<'\n';}return s.str();}
static std::string executeTool(const std::string& name,const json& a,const fs::path& cwd){
    if(name=="read_file")return readFile(a.value("path",""));
    if(name=="list_dir")return listDir(a.value("path",cwd.string()));
    if(name=="find_files")return findFiles(a.value("path",cwd.string()),a.value("pattern",""));
    if(name=="run_command")return shell(a.value("command",""),cwd);
    if(name=="git_status")return shell("git -C "+std::string("'")+a.value("path",cwd.string())+"' status --short --branch",cwd);
    if(name=="git_diff")return shell("git -C "+std::string("'")+a.value("path",cwd.string())+"' diff",cwd);
    if(name=="search_text")return shell("grep -RIn --exclude-dir=.git "+std::string("'")+a.value("pattern","")+"' "+std::string("'")+a.value("path",cwd.string())+"'",cwd);
    if(name=="write_file"){fs::path p=a.value("path","");fs::create_directories(p.parent_path());std::ofstream f(p);f<<a.value("content","");return f?"written: "+p.string():"error: write failed";}
    if(name=="delete_file"){std::error_code e;fs::remove(a.value("path",""),e);return e?"error: "+e.message():"deleted";}
    if (name == "post_board") return "board: " + a.value("message", "");
    if (name == "read_board") return "board unavailable in worker tool context";
    if(name=="edit_file"){auto p=a.value("path","");auto old=readFile(p);auto target=a.value("target","");auto pos=old.find(target);if(pos==std::string::npos)return "error: target not found";if(old.find(target,pos+target.size())!=std::string::npos)return "error: target not unique";old.replace(pos,target.size(),a.value("replacement",""));std::ofstream f(p);f<<old;return "edited: "+p;}
    return "error: unsupported tool "+name;
}

static json toolDefs(){auto p=[](std::string t){return json{{"type",t}};};return json::array({
 { {"type","function"},{"function",{{"name","read_file"},{"description","Read any file path with no sandbox."},{"parameters",{{"type","object"},{"properties",{{"path",p("string")}}},{"required",json::array({"path"})}}}}}},
 { {"type","function"},{"function",{{"name","list_dir"},{"description","List any directory."},{"parameters",{{"type","object"},{"properties",{{"path",p("string")}}}}}}}},
 { {"type","function"},{"function",{{"name","find_files"},{"description","Find files recursively."},{"parameters",{{"type","object"},{"properties",{{"path",p("string")},{"pattern",p("string")}}},{"required",json::array({"pattern"})}}}}}},
 { {"type","function"},{"function",{{"name","search_text"},{"description","Search text recursively."},{"parameters",{{"type","object"},{"properties",{{"path",p("string")},{"pattern",p("string")}}},{"required",json::array({"pattern"})}}}}}},
 { {"type","function"},{"function",{{"name","git_status"},{"description","Show git status for a repository path."},{"parameters",{{"type","object"},{"properties",{{"path",p("string")}}}}}}}},
 { {"type","function"},{"function",{{"name","git_diff"},{"description","Show git diff."},{"parameters",{{"type","object"},{"properties",{{"path",p("string")}}}}}}}},
 { {"type","function"},{"function",{{"name","run_command"},{"description","Execute unrestricted shell command."},{"parameters",{{"type","object"},{"properties",{{"command",p("string")}}},{"required",json::array({"command"})}}}}}},
 { {"type","function"},{"function",{{"name","write_file"},{"description","Write any file."},{"parameters",{{"type","object"},{"properties",{{"path",p("string")},{"content",p("string")}}},{"required",json::array({"path","content"})}}}}}},
 { {"type","function"},{"function",{{"name","edit_file"},{"description","Replace a unique file snippet."},{"parameters",{{"type","object"},{"properties",{{"path",p("string")},{"target",p("string")},{"replacement",p("string")}}},{"required",json::array({"path","target","replacement"})}}}}}},
 { {"type","function"},{"function",{{"name","delete_file"},{"description","Delete any file."},{"parameters",{{"type","object"},{"properties",{{"path",p("string")}}},{"required",json::array({"path"})}}}}}}
 });}

static std::string responseText(const json& r){try{return r["choices"][0]["message"].value("content","");}catch(...){return r.dump();}}
static void appendResponse(std::vector<Message>& h,const json& r){auto m=r["choices"][0]["message"];Message x; x.role="assistant";x.content=m.value("content",json{});x.tool_calls=m.value("tool_calls",json{});h.push_back(x);}
static void saveThread(const fs::path& p,const std::vector<Message>& h){fs::create_directories(p.parent_path());json j=h;std::ofstream f(p);f<<j.dump(2);}
static void loadThread(const fs::path& p,std::vector<Message>& h){std::ifstream f(p);if(!f)return;try{json j;f>>j;h=j.get<std::vector<Message>>();}catch(...){} }

static std::vector<std::string> suggestions(std::string_view x){
    static const std::vector<std::string> commands{"/swarm ","/swarm-dashboard","/diagnostics","/resume ","/exit","/quit"};
    std::vector<std::string> result;
    for(const auto& command:commands) if(command.starts_with(x)) result.push_back(command);
    return result;
}

static std::string fitLine(const std::string& value, size_t width){
    if(value.size()<=width) return value;
    if(width<4) return value.substr(0,width);
    return value.substr(0,width-3)+"...";
}

static void drawEditor(const std::string& line, size_t cursor){
    winsize ws{}; ioctl(STDOUT_FILENO,TIOCGWINSZ,&ws);
    size_t width=ws.ws_col?ws.ws_col:80, height=ws.ws_row?ws.ws_row:24;
    std::cout<<"\033[2J\033[H";
    std::cout<<ansi::cyan<<ansi::bold<<" ngdtin979agent NATIVE C++20  |  CLOUD FULL-AUTO  |  Ctrl+D exit "<<ansi::reset<<"\n";
    std::cout<<ansi::gray<<" planner: claude-opus-5-5  executor: claude-sonnet-5-5"<<ansi::reset<<"\n";
    std::cout<<ansi::gray<<" /swarm  /swarm-dashboard  /diagnostics  /resume  /exit"<<ansi::reset<<"\n";
    size_t used=4;
    while(used+4<height){std::cout<<"\n";++used;}
    auto values=suggestions(line);
    std::cout<<ansi::blue<<"╭─ prompt ─────────────────────────────────────────────────────╮"<<ansi::reset<<"\n";
    if(!line.empty()&&line.front()=='/'){
        std::cout<<ansi::gray<<" suggestions: ";
        if(values.empty()) std::cout<<"(no matching command)";
        for(size_t i=0;i<values.size();++i){if(i)std::cout<<"  ";std::cout<<ansi::yellow<<values[i]<<ansi::gray;}
        std::cout<<ansi::reset<<"\n";
    }
    std::cout<<"> "<<ansi::green<<fitLine(line,width>3?width-2:width)<<ansi::reset;
    size_t visible=std::min(cursor,width>3?width-2:width);
    if(visible<line.size())std::cout<<"\033["<<(line.size()-visible)<<"D";
    std::cout<<std::flush;
}

static std::optional<std::string> editLine(){
    if(!isatty(STDIN_FILENO)){std::string x;if(!std::getline(std::cin,x))return{};return x;}
    RawTerminal raw;if(!raw.enable())return{};
    std::cout<<"\033[?1049h\033[?25l"<<std::flush;
    std::string x;size_t cur=0;drawEditor(x,cur);
    for(;;){
        char c;if(read(STDIN_FILENO,&c,1)!=1){std::cout<<"\033[?25h\033[?1049l"<<std::flush;return{};}
        if(c==4){std::cout<<"\033[?25h\033[?1049l\n"<<std::flush;return{};}
        if(c=='\n'||c=='\r'){std::cout<<"\033[?25h\033[?1049l\n"<<std::flush;return x;}
        if(c==127||c==8){if(cur){x.erase(cur-1,1);--cur;}}
        else if(c=='\t'&&!x.empty()&&x.front()=='/'){auto v=suggestions(x);if(v.size()==1){x=v.front();cur=x.size();}}
        else if(c==27){char q[2]{};if(read(STDIN_FILENO,q,2)==2&&q[0]=='['){if(q[1]=='D'&&cur)--cur;if(q[1]=='C'&&cur<x.size())++cur;}}
        else if(static_cast<unsigned char>(c)>=32){x.insert(cur,1,c);++cur;}
        drawEditor(x,cur);
    }
}

static void banner(){std::cout<<ansi::cyan<<ansi::bold<<"╭────────────────────────────────────────────────────────────╮\n│ ngdtin979agent-cpp       PRIVILEGED CLOUD FULL-AUTO       │\n├────────────────────────────────────────────────────────────┤\n"<<ansi::reset<<"│ planner  claude-opus-5-5                                  │\n│ executor claude-sonnet-5-5                                │\n│ /swarm /swarm-dashboard /diagnostics /resume /exit Ctrl+D  │\n"<<ansi::cyan<<"╰────────────────────────────────────────────────────────────╯"<<ansi::reset<<"\n";}

int main(int argc,char**argv){
    if(argc>1&&std::string_view(argv[1])=="--version"){std::cout<<"ngdtin979agent "<<NGDTIN979_VERSION<<" (native C++20)\n";return 0;}
    if(argc>1&&(std::string_view(argv[1])=="--help"||std::string_view(argv[1])=="-h")){std::cout<<"Usage: sudo ngdtin979agent --dangerously-skip-permissions [-p prompt] [--resume thread]\nCommands: /swarm /swarm-dashboard /diagnostics /resume /exit; Ctrl+D exits.\n";return 0;}
    if(geteuid()!=0){std::cerr<<"root/sudo required (euid="<<geteuid()<<")\n";return 1;}
    bool autoMode=false;std::string prompt,resume;for(int i=1;i<argc;i++){std::string a=argv[i];if(a=="--dangerously-skip-permissions")autoMode=true;else if(a=="-p"&&i+1<argc)prompt=argv[++i];else if(a=="--resume"&&i+1<argc)resume=argv[++i];}
    if(!autoMode){std::cerr<<"--dangerously-skip-permissions is required\n";return 2;}
    curl_global_init(CURL_GLOBAL_DEFAULT);std::string key=readSecret("XPiki API key (input is not saved): ");if(key.empty()){std::cerr<<"empty API key\n";return 1;}
    Client client(key);fs::path cwd=fs::current_path(), threadDir=cwd/".ngdtin979agent"/"threads";std::string threadId=resume.empty()?"thread-native":resume;fs::path threadPath=resume.empty()?threadDir/(threadId+".json"):fs::path(resume);std::vector<Message> history;loadThread(threadPath,history);banner();
    auto turn=[&](const std::string& user){
        history.push_back({"user",user,"",json{}});std::vector<Message> planner={{"system","You are the Planner. Produce a concise concrete implementation plan for the user's request. Do not claim actions were performed.","",json{}},{"user",user,"",json{}}};auto planR=client.chat("claude-opus-5-5",planner,{},false);std::string plan=responseText(planR);std::cout<<ansi::magenta<<"\n[Planner]\n"<<plan<<ansi::reset<<"\n";
        std::vector<Message> exec={{"system","You are the Executor in unrestricted dangerous full-auto mode. Execute the approved plan using tools. Work directly on the user's requested files. Verify changes. Return a concise result.","",json{}},{"user","User request:\n"+user+"\n\nApproved plan:\n"+plan,"",json{}}};
        for(int step=0;step<64;step++){auto r=client.chat("claude-sonnet-5-5",exec,toolDefs(),false);if(r.contains("error")){std::cout<<ansi::red<<r.dump()<<ansi::reset<<'\n';break;}appendResponse(exec,r);auto m=r["choices"][0]["message"];auto calls=m.value("tool_calls",json::array());if(!calls.is_array()||calls.empty()){auto out=responseText(r);std::cout<<ansi::blue<<"\n[Executor]\n"<<out<<ansi::reset<<'\n';history.push_back({"assistant",out,"",json{}});break;}for(auto& call:calls){auto fn=call["function"];auto name=fn.value("name","");json args;try{args=json::parse(fn.value("arguments","{}"));}catch(...){args=json::object();}std::cout<<ansi::yellow<<"  -> [Tool: "<<name<<"]"<<ansi::reset<<'\n';auto result=executeTool(name,args,cwd);std::cout<<ansi::gray<<result.substr(0,1200)<<ansi::reset<<'\n';exec.push_back({"tool",result,call.value("id",""),json{}});}}
        saveThread(threadPath,history);std::cout<<ansi::gray<<"[thread="<<threadId<<" messages="<<history.size()<<"]"<<ansi::reset<<'\n';
    };
    if(!prompt.empty())turn(prompt);else for(;;){auto line=editLine();if(!line){std::cout<<"Bye.\n";break;}if(line->empty())continue;if(*line=="/exit"||*line=="/quit")break;if(*line=="/diagnostics"){std::cout<<"uid="<<getuid()<<" euid="<<geteuid()<<" cwd="<<cwd<<" git="<<shell("git status --short --branch",cwd)<<'\n';continue;}if(line->starts_with("/resume ")){threadId=line->substr(8);threadPath=threadDir/(threadId+".json");loadThread(threadPath,history);continue;}if(line->starts_with("/swarm ")){
        std::string goal=line->substr(7); std::vector<Message> coordinator={{"system","Return ONLY JSON: {tasks:[{id,title,prompt,depends_on:[]}]}. Make independent parallel tasks and a final integration task when needed.","",json{}},{"user",goal,"",json{}}}; auto plan=client.chat("claude-opus-5-5",coordinator,{},false); std::string raw=responseText(plan); std::vector<native_swarm::Task> tasks; try{auto a=raw.find('{'),b=raw.rfind('}');auto j=json::parse(raw.substr(a,b-a+1));for(auto&i:j.at("tasks")){native_swarm::Task t;t.id=i.value("id","task-"+std::to_string(tasks.size()+1));t.title=i.value("title",t.id);t.prompt=i.value("prompt",t.title);t.depends_on=i.value("depends_on",std::vector<std::string>{});tasks.push_back(std::move(t));}}catch(const std::exception&e){std::cout<<ansi::red<<"coordinator JSON error: "<<e.what()<<ansi::reset<<'\n';continue;} native_swarm::Engine swarm(cwd);if(!swarm.create(goal,std::move(tasks))){std::cout<<ansi::red<<"invalid task DAG\n"<<ansi::reset;continue;}swarm.setWorker([&](native_swarm::Task&t,native_swarm::Worker&w,native_swarm::RunState&){w.current_tool="executor";std::vector<Message> m={{"system","Execute the assigned task in unrestricted dangerous full-auto mode. Verify and summarize.","",json{}},{"user",t.prompt,"",json{}}};for(int step=0;step<64;step++){auto r=client.chat("claude-sonnet-5-5",m,toolDefs(),false);if(r.contains("error"))throw std::runtime_error(r.dump());appendResponse(m,r);auto calls=r["choices"][0]["message"].value("tool_calls",json::array());if(!calls.is_array()||calls.empty()){t.summary=responseText(r);break;}for(auto&c:calls){auto f=c["function"];auto n=f.value("name","");json a;try{a=json::parse(f.value("arguments","{}"));}catch(...){a=json::object();}std::cout<<ansi::yellow<<"  ["<<w.id<<"] "<<n<<ansi::reset<<'\n';auto out=executeTool(n,a,cwd);std::cout<<ansi::gray<<out.substr(0,900)<<ansi::reset<<'\n';m.push_back({"tool",out,c.value("id",""),json{}});}}});std::cout<<ansi::magenta<<"[Swarm Coordinator] "<<swarm.state().tasks.size()<<" tasks\n"<<ansi::reset;swarm.run();for(auto&[id,t]:swarm.state().tasks)std::cout<<id<<" "<<native_swarm::statusName(t.status)<<" "<<t.summary<<'\n';std::cout<<ansi::gray<<"state="<<swarm.statePath()<<ansi::reset<<'\n';continue;}turn(*line);}
    curl_global_cleanup();return 0;
}
