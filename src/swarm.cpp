#include "swarm.hpp"
#include <algorithm>
#include <chrono>
#include <fstream>
#include <random>
#include <set>
#include <nlohmann/json.hpp>

namespace native_swarm {
using json=nlohmann::json;
static std::string id(){auto now=std::chrono::system_clock::now().time_since_epoch().count();return "swarm-"+std::to_string(now);}
std::string statusName(Status s){switch(s){case Status::Pending:return "pending";case Status::Ready:return "ready";case Status::Running:return "running";case Status::Done:return "done";case Status::Failed:return "failed";case Status::Blocked:return "blocked";case Status::Cancelled:return "cancelled";}return "unknown";}
static void to_json(json&j,const Task&t){j={{"id",t.id},{"title",t.title},{"prompt",t.prompt},{"depends_on",t.depends_on},{"status",statusName(t.status)},{"worker",t.worker},{"summary",t.summary},{"files_changed",t.files_changed},{"attempts",t.attempts}};}
static void to_json(json&j,const Worker&w){j={{"id",w.id},{"task_id",w.task_id},{"status",statusName(w.status)},{"current_tool",w.current_tool},{"requests",w.requests},{"tokens",w.tokens}};}
static Status parseStatus(const std::string&s){for(auto x:{Status::Pending,Status::Ready,Status::Running,Status::Done,Status::Failed,Status::Blocked,Status::Cancelled})if(statusName(x)==s)return x;return Status::Pending;}
static void from_json(const json&j,Task&t){t.id=j.value("id","");t.title=j.value("title","");t.prompt=j.value("prompt",t.title);t.depends_on=j.value("depends_on",std::vector<std::string>{});t.status=parseStatus(j.value("status","pending"));t.worker=j.value("worker","");t.summary=j.value("summary","");t.files_changed=j.value("files_changed",std::vector<std::string>{});t.attempts=j.value("attempts",0);}
static void from_json(const json&j,Worker&w){w.id=j.value("id","");w.task_id=j.value("task_id","");w.status=parseStatus(j.value("status","pending"));w.current_tool=j.value("current_tool","");w.requests=j.value("requests",0);w.tokens=j.value("tokens",0);}
Engine::Engine(std::filesystem::path root):root_(std::move(root)),state_path_(root_/".ndta"/"swarm"/"latest"/"state.json"){std::filesystem::create_directories(state_path_.parent_path());}
void Engine::setWorker(WorkerFn w){worker_=std::move(w);}
bool Engine::create(std::string goal,std::vector<Task> tasks){
    {
        std::lock_guard l(mu_); state_={}; state_.run_id=id(); state_.goal=std::move(goal); state_.status=Status::Pending;
        for(auto&t:tasks){if(t.id.empty())return false;if(t.prompt.empty())t.prompt=t.title;state_.tasks[t.id]=std::move(t);}
        state_path_=root_/".ndta"/"swarm"/state_.run_id/"state.json"; std::filesystem::create_directories(state_path_.parent_path());
        if(!validDAG()) return false;
    }
    return save();
}
bool Engine::validDAG()const{for(auto&[id,t]:state_.tasks){std::set<std::string>seen;std::function<bool(const std::string&)>visit=[&](const std::string&x){if(!state_.tasks.contains(x))return false;if(!seen.insert(x).second)return false;for(auto&d:state_.tasks.at(x).depends_on)if(!visit(d))return false;seen.erase(x);return true;};if(!visit(id))return false;}return true;}
std::vector<std::string> Engine::ready()const{std::vector<std::string>out;for(auto&[id,t]:state_.tasks)if(t.status==Status::Pending||t.status==Status::Ready){bool ok=true;for(auto&d:t.depends_on){auto it=state_.tasks.find(d);if(it==state_.tasks.end()||it->second.status!=Status::Done)ok=false;}if(ok)out.push_back(id);}return out;}
void Engine::refreshBlocked(){for(auto&[id,t]:state_.tasks)if(t.status==Status::Pending){for(auto&d:t.depends_on){auto it=state_.tasks.find(d);if(it!=state_.tasks.end()&&(it->second.status==Status::Failed||it->second.status==Status::Blocked||it->second.status==Status::Cancelled)){t.status=Status::Blocked;t.summary="bị chặn bởi "+d;break;}}}}
bool Engine::run(){if(!worker_||!validDAG())return false;state_.status=Status::Running;save();for(;;){if(cancelled_){for(auto&[_,t]:state_.tasks)if(t.status==Status::Pending||t.status==Status::Ready)t.status=Status::Cancelled;state_.status=Status::Cancelled;save();return false;}refreshBlocked();auto ids=ready();if(ids.empty()){bool active=false;for(auto&[_,t]:state_.tasks)if(t.status==Status::Running||t.status==Status::Pending||t.status==Status::Ready)active=true;if(!active)break;std::this_thread::yield();continue;}std::vector<std::thread>threads;for(auto&taskId:ids){auto&task=state_.tasks[taskId];task.status=Status::Running;task.attempts++;Worker worker{"worker-"+taskId,taskId,Status::Running,"",0,0};task.worker=worker.id;state_.workers[worker.id]=worker;threads.emplace_back([this,taskId,worker=std::move(worker)]()mutable{try{worker_(state_.tasks[taskId],worker,state_);std::lock_guard l(mu_);if(state_.tasks[taskId].status==Status::Running){state_.tasks[taskId].status=Status::Done;state_.tasks[taskId].summary="completed";}state_.workers[worker.id]=worker;}catch(const std::exception&e){std::lock_guard l(mu_);state_.tasks[taskId].status=Status::Failed;state_.tasks[taskId].summary=e.what();state_.workers[worker.id].status=Status::Failed;}});}for(auto&t:threads)t.join();save();}bool failed=false;for(auto&[_,t]:state_.tasks)if(t.status==Status::Failed||t.status==Status::Blocked)failed=true;state_.status=failed?Status::Failed:Status::Done;state_.summary=failed?"một hoặc nhiều tác vụ thất bại hoặc bị chặn":"tất cả tác vụ có thể chạy đã hoàn tất";save();return !failed;}
void Engine::cancel(){cancelled_=true;}
const RunState&Engine::state()const{return state_;}
std::filesystem::path Engine::statePath()const{return state_path_;}
std::string Engine::post(std::string m){std::string result;{std::lock_guard l(mu_);state_.board.push_back(std::move(m));result=state_.board.back();}save();return result;}
bool Engine::save()const{std::lock_guard l(mu_);json j={{"run_id",state_.run_id},{"goal",state_.goal},{"status",statusName(state_.status)},{"summary",state_.summary},{"board",state_.board},{"tasks",json::object()},{"workers",json::object()}};for(auto&[id,t]:state_.tasks)j["tasks"][id]=t;for(auto&[id,w]:state_.workers)j["workers"][id]=w;std::ofstream f(state_path_);if(!f)return false;f<<j.dump(2);return true;}
bool Engine::load(const std::filesystem::path&p){std::ifstream f(p);if(!f)return false;json j;try{f>>j;}catch(...){return false;}std::lock_guard l(mu_);state_.run_id=j.value("run_id","");state_.goal=j.value("goal","");state_.status=parseStatus(j.value("status","pending"));state_.summary=j.value("summary","");state_.board=j.value("board",std::vector<std::string>{});state_.tasks.clear();for(auto&[id,v]:j["tasks"].items())state_.tasks[id]=v.get<Task>();state_.workers.clear();for(auto&[id,v]:j["workers"].items())state_.workers[id]=v.get<Worker>();state_path_=p;return true;}
}
