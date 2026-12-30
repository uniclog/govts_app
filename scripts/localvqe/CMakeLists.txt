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
enable_language(RC)
file(WRITE "${CMAKE_CURRENT_BINARY_DIR}/model.rc" "1 RCDATA \"${LOCALVQE_MODEL}\"\n")
set_source_files_properties("${CMAKE_CURRENT_BINARY_DIR}/model.rc" PROPERTIES
    OBJECT_DEPENDS "${LOCALVQE_MODEL}")
add_library(localvqe_objects OBJECT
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
target_include_directories(localvqe_objects PRIVATE "${source}" "${source}/gtcrn")
target_compile_definitions(localvqe_objects PRIVATE LOCALVQE_HAS_GTCRN LOCALVQE_BUILD)
target_link_libraries(localvqe_objects PRIVATE ggml)
add_library(localvqe_static STATIC $<TARGET_OBJECTS:localvqe_objects>)
target_link_libraries(localvqe_static PRIVATE ggml)
add_library(localvqe SHARED "${CMAKE_CURRENT_BINARY_DIR}/model.rc" $<TARGET_OBJECTS:localvqe_objects>)
target_link_libraries(localvqe PRIVATE ggml)
set_target_properties(localvqe PROPERTIES PREFIX "" OUTPUT_NAME "LocalVQE"
    RUNTIME_OUTPUT_DIRECTORY "${CMAKE_BINARY_DIR}/lib")
target_link_options(localvqe PRIVATE -static -s)
