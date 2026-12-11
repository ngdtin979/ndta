#include <algorithm>
#include <array>
#include <cerrno>
#include <chrono>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <filesystem>
#include <fstream>
#include <iostream>
#include <optional>
#include <sstream>
#include <string>
#include <string_view>
#include <thread>
#include <unistd.h>
#include <sys/ioctl.h>
#include <termios.h>
#include <sys/wait.h>

#include <curl/curl.h>
#include <nlohmann/json.hpp>

using json = nlohmann::json;
namespace fs = std::filesystem;

namespace ansi {
constexpr std::string_view reset = "\033[0m";
constexpr std::string_view bold = "\033[1m";
constexpr std::string_view cyan = "\033[38;5;81m";
constexpr std::string_view blue = "\033[38;5;75m";
constexpr std::string_view green = "\033[38;5;114m";
constexpr std::string_view yellow = "\033[38;5;221m";
constexpr std::string_view red = "\033[38;5;203m";
constexpr std::string_view gray = "\033[38;5;245m";
}

class RawTerminal {
    termios old_{};
    bool active_ = false;
public:
    bool enable() {
        if (!isatty(STDIN_FILENO)) return false;
        if (tcgetattr(STDIN_FILENO, &old_) != 0) return false;
        termios raw = old_;
        raw.c_lflag &= static_cast<unsigned long>(~(ICANON | ECHO | IEXTEN));
        raw.c_iflag &= static_cast<unsigned long>(~(IXON | ICRNL));
        raw.c_cc[VMIN] = 1;
        raw.c_cc[VTIME] = 0;
        if (tcsetattr(STDIN_FILENO, TCSAFLUSH, &raw) != 0) return false;
        active_ = true;
        return true;
    }
    ~RawTerminal() { if (active_) tcsetattr(STDIN_FILENO, TCSAFLUSH, &old_); }
};

static size_t curlWrite(char* ptr, size_t size, size_t count, void* userdata) {
    auto* out = static_cast<std::string*>(userdata);
    out->append(ptr, size * count);
    return size * count;
}

static std::string cloudRequest(const std::string& apiKey, const std::string& prompt) {
    CURL* curl = curl_easy_init();
    if (!curl) return "curl initialization failed";
    json payload = {
        {"model", "claude-opus-5-5"},
        {"messages", json::array({{{"role", "user"}, {"content", prompt}}})},
        {"stream", false}
    };
    std::string response;
    struct curl_slist* headers = nullptr;
    headers = curl_slist_append(headers, "Content-Type: application/json");
    headers = curl_slist_append(headers, ("Authorization: Bearer " + apiKey).c_str());
    curl_easy_setopt(curl, CURLOPT_URL, "https://api.xpiki.com/v1/chat/completions");
    curl_easy_setopt(curl, CURLOPT_HTTPHEADER, headers);
    curl_easy_setopt(curl, CURLOPT_POSTFIELDS, payload.dump().c_str());
    curl_easy_setopt(curl, CURLOPT_WRITEFUNCTION, curlWrite);
    curl_easy_setopt(curl, CURLOPT_WRITEDATA, &response);
    curl_easy_setopt(curl, CURLOPT_CONNECTTIMEOUT, 30L);
    curl_easy_setopt(curl, CURLOPT_TIMEOUT, 0L);
    auto code = curl_easy_perform(curl);
    curl_slist_free_all(headers);
    curl_easy_cleanup(curl);
    if (code != CURLE_OK) return std::string("network error: ") + curl_easy_strerror(code);
    try {
        auto body = json::parse(response);
        if (body.contains("error")) return body["error"].dump();
        if (body.contains("choices") && !body["choices"].empty()) {
            return body["choices"][0].value("message", json{}).value("content", response);
        }
    } catch (...) {}
    return response;
}

static std::string readLineHidden(const std::string& prompt) {
    std::cerr << prompt;
    std::string value;
    std::getline(std::cin, value);
    std::cerr << '\n';
    return value;
}

static std::string gitStatus(const fs::path& path) {
    auto command = "git -C '" + path.string() + "' status --short --branch 2>&1";
    std::array<char, 4096> buffer{};
    std::string output;
    FILE* pipe = popen(command.c_str(), "r");
    if (!pipe) return "git unavailable";
    while (fgets(buffer.data(), buffer.size(), pipe)) output += buffer.data();
    int code = pclose(pipe);
    if (code != 0) return "not a git repository: " + path.string();
    return output;
}

static std::vector<std::string> suggestions(std::string_view input) {
    static const std::vector<std::string> commands{
        "/swarm ", "/swarm-dashboard", "/diagnostics", "/exit", "/quit"
    };
    std::vector<std::string> result;
    for (const auto& command : commands) {
        if (command.starts_with(input)) result.push_back(command);
    }
    return result;
}

static void printBanner(const fs::path& cwd) {
    std::cout << ansi::cyan << ansi::bold
              << "╭────────────────────────────────────────────────────────────╮\n"
              << "│ ngdtin979agent-cpp       PRIVILEGED CLOUD FULL-AUTO       │\n"
              << "├────────────────────────────────────────────────────────────┤\n"
              << ansi::reset
              << "│ planner  claude-opus-5-5                                  │\n"
              << "│ executor claude-sonnet-5-5                                │\n"
              << "│ workspace " << cwd.string().substr(0, 47) << "\n"
              << "│ /swarm  /swarm-dashboard  /diagnostics  /exit  Ctrl+D     │\n"
              << ansi::cyan << "╰────────────────────────────────────────────────────────────╯"
              << ansi::reset << "\n";
}

static void diagnostics() {
    std::cout << ansi::blue << ansi::bold << "\nSYSTEM DIAGNOSTICS\n" << ansi::reset;
    std::cout << "uid=" << getuid() << " euid=" << geteuid() << '\n';
    std::cout << "cwd=" << fs::current_path() << '\n';
    std::cout << "stdin_tty=" << (isatty(STDIN_FILENO) ? "yes" : "no") << '\n';
    std::cout << "stdout_tty=" << (isatty(STDOUT_FILENO) ? "yes" : "no") << '\n';
    std::cout << "git=" << (system("command -v git >/dev/null 2>&1") == 0 ? "available" : "missing") << '\n';
    std::cout << "curl=" << curl_version() << '\n';
    std::cout << "workspace_git:\n" << gitStatus(fs::current_path());
}

static void printSuggestions(const std::string& input) {
    if (input.empty() || input.front() != '/') return;
    auto values = suggestions(input);
    if (values.empty()) return;
    std::cout << "\r\033[K" << ansi::gray << "suggestions: ";
    for (size_t i = 0; i < values.size(); ++i) {
        if (i) std::cout << "  ";
        std::cout << ansi::yellow << values[i] << ansi::gray;
    }
    std::cout << ansi::reset << '\n' << "ngdtin979agent › " << input << std::flush;
}

static std::optional<std::string> editLine() {
    if (!isatty(STDIN_FILENO)) {
        std::string line;
        if (!std::getline(std::cin, line)) return std::nullopt;
        return line;
    }
    RawTerminal raw;
    if (!raw.enable()) return std::nullopt;
    std::string line;
    size_t cursor = 0;
    std::cout << "ngdtin979agent › " << std::flush;
    while (true) {
        char c = 0;
        if (read(STDIN_FILENO, &c, 1) != 1) return std::nullopt;
        if (c == 4) { std::cout << "\n"; return std::nullopt; }
        if (c == '\n' || c == '\r') { std::cout << "\n"; return line; }
        if (c == 127 || c == 8) {
            if (cursor > 0) { line.erase(cursor - 1, 1); --cursor; }
        } else if (c == '\t' && !line.empty() && line.front() == '/') {
            auto values = suggestions(line);
            if (values.size() == 1) { line = values.front(); cursor = line.size(); }
        } else if (c == 27) {
            char seq[2]{};
            if (read(STDIN_FILENO, seq, 2) == 2 && seq[0] == '[' && seq[1] == 'D' && cursor > 0) --cursor;
            else if (seq[0] == '[' && seq[1] == 'C' && cursor < line.size()) ++cursor;
        } else if (static_cast<unsigned char>(c) >= 32) {
            line.insert(cursor, 1, c); ++cursor;
        }
        std::cout << "\r\033[Kngdtin979agent › " << ansi::green << line << ansi::reset;
        if (cursor < line.size()) std::cout << "\033[" << (line.size() - cursor) << 'D';
        std::cout << std::flush;
        if (!line.empty() && line.front() == '/') printSuggestions(line);
    }
}

int main(int argc, char** argv) {
    if (argc > 1 && std::string_view(argv[1]) == "--version") {
        std::cout << "ngdtin979agent " << NGDTIN979_VERSION << " (C++20)\n";
        return 0;
    }
    if (geteuid() != 0) {
        std::cerr << ansi::red << "error: root/sudo required (euid=" << geteuid() << ")\n" << ansi::reset;
        return 1;
    }
    if (argc < 2 || std::string_view(argv[1]) != "--dangerously-skip-permissions") {
        std::cerr << ansi::red << "error: --dangerously-skip-permissions is required\n" << ansi::reset;
        return 2;
    }
    curl_global_init(CURL_GLOBAL_DEFAULT);
    std::string key = readLineHidden("XPiki API key (input is not saved): ");
    if (key.empty()) { std::cerr << "error: API key is empty\n"; curl_global_cleanup(); return 1; }
    printBanner(fs::current_path());
    while (true) {
        auto line = editLine();
        if (!line) { std::cout << "Bye.\n"; curl_global_cleanup(); return 0; }
        if (line->empty()) continue;
        if (*line == "/exit" || *line == "/quit") { curl_global_cleanup(); return 0; }
        if (*line == "/diagnostics") { diagnostics(); continue; }
        if (*line == "/swarm-dashboard") { std::cout << ansi::cyan << "Swarm dashboard is active in the TUI build.\n" << ansi::reset; continue; }
        if (line->starts_with("/swarm ")) { std::cout << ansi::yellow << "swarm goal: " << line->substr(7) << ansi::reset << '\n'; continue; }
        std::cout << ansi::blue << "[cloud] " << ansi::reset << std::flush;
        std::cout << cloudRequest(key, *line) << '\n';
    }
}
