cmake_minimum_required(VERSION 3.20)
project(govots_localvqe LANGUAGES C CXX)

# Build just the CPU libraries used by the desktop client.
set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_ARCHIVE_OUTPUT_DIRECTORY "${CMAKE_BINARY_DIR}/lib")
set(CMAKE_STATIC_LIBRARY_PREFIX "lib")
set(BUILD_SHARED_LIBS OFF CACHE BOOL "" FORCE)
set(GGML_BUILD_TESTS OFF CACHE BOOL "" FORCE)
set(GGML_BUILD_EXAMPLES OFF CACHE BOOL "" FORCE)
set(GGML_NATIVE OFF CACHE BOOL "" FORCE)
set(GGML_BACKEND_DL OFF CACHE BOOL "" FORCE)
set(GGML_OPENMP OFF CACHE BOOL "" FORCE)
set(GGML_CCACHE OFF CACHE BOOL "" FORCE)
set(GGML_AVX2 ON CACHE BOOL "" FORCE)
set(GGML_FMA ON CACHE BOOL "" FORCE)
set(GGML_F16C ON CACHE BOOL "" FORCE)

set(source "${LOCALVQE_SOURCE}/ggml")
add_subdirectory("${source}/vendor/ggml" ggml EXCLUDE_FROM_ALL)
add_library(localvqe STATIC
    "${source}/common.cpp"
    "${source}/daf_frontend.cpp"
    "${source}/localvqe_api.cpp"
    "${source}/localvqe_graph.cpp"
    "${source}/model_hash.cpp"
    "${source}/gtcrn/gtcrn.cpp"
    "${source}/gtcrn/gtcrn_ggml.cpp"
)
# The STFT is plain loops that need these flags to be vectorised.
set_source_files_properties("${source}/gtcrn/gtcrn.cpp" PROPERTIES COMPILE_OPTIONS
    "-mavx2;-mfma;-fno-math-errno;-fno-trapping-math;-fno-signed-zeros;-fassociative-math")
target_include_directories(localvqe PRIVATE "${source}" "${source}/gtcrn")
target_compile_definitions(localvqe PRIVATE LOCALVQE_HAS_GTCRN LOCALVQE_BUILD)
target_link_libraries(localvqe PRIVATE ggml)
