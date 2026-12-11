# Lộ trình ndta

## v1.0 — Điều phối lõi, swarm song song và HUD terminal (hiện tại)

- Agent cloud-only native C++20, binary Linux x86_64 được build trong GitHub Actions.
- Hai model cố định: `claude-opus-5-5` lập kế hoạch và `claude-sonnet-5-5` thực thi.
- Tự phát hiện workspace, lưu luồng JSON và giữ ngữ cảnh qua các phiên.
- Bộ công cụ toàn quyền: đọc/ghi/sửa/xóa file, duyệt thư mục, tìm kiếm, Git và chạy shell.
- Engine swarm `/swarm` chạy đồ thị tác vụ có phụ thuộc bằng các worker song song.
- Giao diện terminal toàn màn hình có màu sắc, gợi ý slash command, hoàn thành bằng Tab và điều hướng lịch sử.
- Giao diện và tài liệu tiếng Việt, lệnh chính là `sudo ndta`.

## v1.5 — Cô lập workspace và hiểu biết repository

- Sandbox `git worktree` tùy chọn cho từng worker, tự merge và báo xung đột.
- Index AST/symbol cho Python, JavaScript/TypeScript, Rust và C/C++ để giảm token.
- Checkpoint theo diff và khôi phục nhanh dưới `.ndta/checkpoints/`.
- Bộ nhớ dự án liên phiên dưới `.ndta/memory.md` sau khi xác minh thay đổi.

## v2.0 — MCP, runner phân tán và vòng lặp tự động

- Client MCP stdio và Streamable HTTP cho database, browser, ADB, CI API.
- Pipeline CI/GitHub Issue → swarm → build → test tự động.
- Runner cloud từ xa qua gRPC/SSE mã hóa.
- Phát lại phiên và profiler telemetry cho chi phí token, TTFT và critical path.
