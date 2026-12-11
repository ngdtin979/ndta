cmake_minimum_required(VERSION 3.20)
project(ngdtin979agent LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 20)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)
add_compile_options(-Wall -Wextra -Wpedantic -O3 -march=native -mtune=native)

find_package(CURL REQUIRED)
find_package(nlohmann_json REQUIRED)

add_executable(ngdtin979agent-cpp src/main.cpp)
target_link_libraries(ngdtin979agent-cpp PRIVATE CURL::libcurl nlohmann_json::nlohmann_json pthread)
target_compile_definitions(ngdtin979agent-cpp PRIVATE NGDTIN979_VERSION="dev-cpp")

install(TARGETS ngdtin979agent-cpp RUNTIME DESTINATION bin)
