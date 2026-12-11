#pragma once
#include <atomic>
#include <condition_variable>
#include <filesystem>
#include <functional>
#include <map>
#include <mutex>
#include <optional>
#include <queue>
#include <string>
#include <thread>
#include <unordered_map>
#include <vector>

namespace native_swarm {

enum class Status { Pending, Ready, Running, Done, Failed, Blocked, Cancelled };
struct Task {
    std::string id;
    std::string title;
    std::string prompt;
    std::vector<std::string> depends_on;
    Status status = Status::Pending;
    std::string worker;
    std::string summary;
    std::vector<std::string> files_changed;
    int attempts = 0;
};
struct Worker {
    std::string id;
    std::string task_id;
    Status status = Status::Pending;
    std::string current_tool;
    int requests = 0;
    int tokens = 0;
};
struct RunState {
    std::string run_id;
    std::string goal;
    Status status = Status::Pending;
    std::map<std::string, Task> tasks;
    std::map<std::string, Worker> workers;
    std::vector<std::string> board;
    std::string summary;
};

std::string statusName(Status status);
class Engine {
public:
    using WorkerFn = std::function<void(Task&, Worker&, RunState&)>;
    explicit Engine(std::filesystem::path root);
    void setWorker(WorkerFn worker);
    bool load(const std::filesystem::path& path);
    bool save() const;
    bool create(std::string goal, std::vector<Task> tasks);
    bool run();
    void cancel();
    const RunState& state() const;
    std::filesystem::path statePath() const;
    std::string post(std::string message);
private:
    bool validDAG() const;
    std::vector<std::string> ready() const;
    void refreshBlocked();
    std::filesystem::path root_;
    std::filesystem::path state_path_;
    RunState state_;
    WorkerFn worker_;
    std::atomic<bool> cancelled_{false};
    mutable std::mutex mu_;
};
}
