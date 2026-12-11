# Hướng dẫn cho tác nhân

Đây là dự án native C++20. Mọi thay đổi được thực hiện trực tiếp trên nhánh `main`; không tạo nhánh riêng cho công việc thường ngày.

Việc build và phát hành do GitHub Actions đảm nhiệm. VPS cài đặt bằng cách tải binary release qua `install.sh`, không cần compiler hay source checkout.

Lệnh kiểm tra dành cho workflow:

```bash
cmake -S . -B build -G Ninja -DCMAKE_BUILD_TYPE=Release
cmake --build build -j$(nproc)
./build/ndta-cpp --version
```

Không đưa lại mã Go, module Go hoặc workflow Go. Khóa API phải chỉ tồn tại trong bộ nhớ và tuyệt đối không commit secret. Agent hoạt động cloud-only, yêu cầu root trên Unix và luôn chạy chế độ tự động toàn quyền. Tùy chọn `--dangerously-skip-permissions` chỉ được chấp nhận để tương thích ngược, không còn bắt buộc.

Toàn bộ giao diện người dùng, tài liệu và thông báo CLI phải dùng tiếng Việt. Giữ nguyên tên API, tên model, tên công cụ kỹ thuật, đường dẫn và định danh mã nguồn khi cần tương thích.
