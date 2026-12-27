cmake_minimum_required(VERSION 3.20)
project(govots_aec3 LANGUAGES C CXX)

# Build the echo canceller of WebRTC as one static library for the desktop client.
set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_ARCHIVE_OUTPUT_DIRECTORY "${CMAKE_BINARY_DIR}/lib")
set(CMAKE_STATIC_LIBRARY_PREFIX "lib")

set(webrtc "${AEC3_SOURCE}/webrtc")
# The revision is pinned, so the list of files cannot change unnoticed.
file(GLOB_RECURSE sources "${webrtc}/*.c" "${webrtc}/*.cc")
list(FILTER sources EXCLUDE REGEX "(_mips|_neon|_arm|_armv7|_android|deadlocked|test_utils|_testing_common|_chirp_source)\\.(c|cc)$")

# Only Abseil's plain sources that WebRTC links with are needed.
file(GLOB_RECURSE absl "${ABSEIL_SOURCE}/absl/*.cc")
list(FILTER absl INCLUDE REGEX "/absl/(base|debugging|numeric|strings|synchronization|time|types)/")
list(FILTER absl EXCLUDE REGEX "(_test|_testing|_benchmark|_benchmarks|_test_common|_test_helpers|test_util|test_utils)\\.cc$|/testing/|/benchmarks/|mock|_fuzz")

# MinGW's WinRT headers fail to compile. Use Abseil's fallback for local time
# zone lookup by targeting the original Windows 10 SDK in this file alone.
if(MINGW)
    set_source_files_properties("${ABSEIL_SOURCE}/absl/time/internal/cctz/src/time_zone_lookup.cc"
        PROPERTIES COMPILE_DEFINITIONS "NTDDI_VERSION=NTDDI_WIN10")
endif()

add_library(aec3 STATIC "${CMAKE_CURRENT_SOURCE_DIR}/aec3.cc" ${sources} ${absl})
target_include_directories(aec3 PRIVATE "${webrtc}" "${ABSEIL_SOURCE}")
target_compile_definitions(aec3 PRIVATE
    WEBRTC_WIN NOMINMAX _WINSOCKAPI_ _USE_MATH_DEFINES __STDC_FORMAT_MACROS=1
    WEBRTC_LIBRARY_IMPL WEBRTC_ENABLE_AVX2 WEBRTC_APM_DEBUG_DUMP=0)
# Some WebRTC files rely on <cstdint> arriving through other headers.
target_compile_options(aec3 PRIVATE -w -ffunction-sections -fdata-sections "$<$<COMPILE_LANGUAGE:CXX>:SHELL:-include cstdint>")
# WebRTC picks these at run time, so the rest must stay on the x86-64 baseline.
set(avx2 ${sources})
list(FILTER avx2 INCLUDE REGEX "_avx2\\.cc$")
set_source_files_properties(${avx2} PROPERTIES COMPILE_OPTIONS "-mavx2;-mfma")
