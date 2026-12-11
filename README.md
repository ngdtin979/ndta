# ndta

Trợ lý lập trình đám mây native C++20 cho XPiki Anthropic. Mã nguồn và bản phát hành đều công khai; VPS không cần mã nguồn, trình biên dịch hay CMake. Script cài đặt chỉ tải binary đã phát hành và kiểm tra SHA256.

## Cài đặt trên VPS

```bash
curl -fsSL https://raw.githubusercontent.com/ngdtin979/ndta/main/install.sh | sudo bash
```

Script tải binary `ndta-linux-amd64` từ GitHub Releases, xác minh checksum rồi cài vào `/usr/local/bin/ndta`. VPS không build cục bộ; GitHub Actions đảm nhiệm build và phát hành.

## Khởi chạy

```bash
sudo ndta
```

Chế độ tự động toàn quyền là lõi mặc định, không cần truyền `--dangerously-skip-permissions`. Khóa XPiki được nhập lúc chạy, chỉ giữ trong bộ nhớ và không bao giờ lưu xuống đĩa.

## Điều hướng giao diện

- `↑` `↓`: duyệt lịch sử câu lệnh; khi đang gõ `/`, duyệt danh sách gợi ý.
- `Tab`: hoàn thành lệnh slash.
- `←` `→`: di chuyển con trỏ.
- `Ctrl+A` / `Ctrl+E`: về đầu / cuối dòng.
- `Ctrl+U` / `Ctrl+K`: xóa từ đầu / đến cuối dòng.
- `Ctrl+W`: xóa từ cuối cùng.
- `Enter`: gửi yêu cầu.
- `Ctrl+D`: thoát.
- `Ctrl+C`: hủy dòng đang nhập.

## Cập nhật

Cập nhật binary lên bản phát hành mới nhất trên GitHub, không cần compiler hoặc source code:

```bash
sudo ndta --update
```

`--update` tải `install.sh` từ repository chính thức, tải binary kèm SHA256 và thay thế `/usr/local/bin/ndta`.

## Lệnh

```text
/swarm <mục tiêu>       Điều phối đồ thị tác vụ và chạy worker song song
/swarm-dashboard        Mở bảng điều khiển swarm
/diagnostics            Xem chẩn đoán runtime
/resume <luồng>         Tiếp tục một luồng JSON
/exit hoặc Ctrl+D        Thoát
```

## Mô hình

- Lập kế hoạch: `claude-opus-5-5`.
- Thực thi: `claude-sonnet-5-5`.
- API: `https://api.xpiki.com/v1`.
- Công cụ file, Git và shell hoạt động với toàn quyền theo yêu cầu của người dùng.

## Phát hành

Bản phát hành mới nhất:

https://github.com/ngdtin979/ndta/releases/tag/latest

- GitHub Actions build, kiểm tra checksum và publish binary; VPS chỉ tải về rồi sử dụng.
- `--update` cập nhật binary trực tiếp từ GitHub Releases.

## Phạm vi cloud

ndta hiện là cloud-connected: model inference chạy qua XPiki API, còn mã nguồn/build/release được GitHub Actions đảm nhiệm. TUI và quyền truy cập file/shell vẫn chạy trên máy người dùng để agent có thể sửa workspace. GitHub không cung cấp một terminal SSH tương tác luôn chạy miễn phí, vì vậy không thể chuyển toàn bộ runtime của ndta lên GitHub mà vẫn giữ nguyên mô hình hoạt động hiện tại. Có thể mở rộng sau bằng GitHub Actions workflow_dispatch cho các tác vụ headless, nhưng API key, workspace và log cần được quản lý riêng.
