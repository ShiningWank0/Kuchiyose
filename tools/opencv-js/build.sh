#!/bin/sh
# OpenCV.js を作る。emscripten/emsdk のコンテナの中で、OpenCV のソースのフォルダーを今のフォルダーにして動かす。
#
#   sh build.sh <出す先のフォルダー>
#
# 出すもの: opencv.js(UMD の JS)と opencv_js.wasm(WebAssembly。別のファイル)と、一緒に配る著作権表示:
#   LICENSE(OpenCV、Apache-2.0)、LICENSE-emscripten(JS の糸と wasm に入る Emscripten の部分、MIT/NCSA)、
#   COPYRIGHT-musl(wasm に入る musl libc、MIT)。後の 2 つはコンテナの中の emscripten から写す。
# - --disable_single_file: WebAssembly を JS に埋め込まない(CSP の 'wasm-unsafe-eval' だけで読めるように)。
# - DYNAMIC_EXECUTION=0: embind が new Function・eval を使わない形にする(CSP に 'unsafe-eval' を足さない)。
# - Emscripten 4.0.20 からの embind は C++17 が要る(OpenCV の modules/js/CMakeLists.txt が確かめる)。
# - BUILD_INFO_SKIP_SYSTEM_VERSION: OpenCV の作りの情報(getBuildInformation)に、作った機械のカーネルの版を
#   書き込まない(機械が変わっても同じものが出るように)。時刻は ci.sh が SOURCE_DATE_EPOCH で固定する。
# - 四隅の検出に要らないモジュールとテスト・例は作らない。
set -eu
out="$1"
here="$(cd "$(dirname "$0")" && pwd)"
build="$(pwd)/build_js"
rm -rf "${build}"
emcmake python3 ./platforms/js/build_js.py "${build}" \
  --build_wasm \
  --disable_single_file \
  --config "${here}/opencv_js.config.py" \
  --build_flags "-s DYNAMIC_EXECUTION=0" \
  --cmake_option=-DCMAKE_CXX_STANDARD=17 \
  --cmake_option=-DBUILD_INFO_SKIP_SYSTEM_VERSION=ON \
  --cmake_option=-DBUILD_opencv_calib3d=OFF \
  --cmake_option=-DBUILD_opencv_dnn=OFF \
  --cmake_option=-DBUILD_opencv_features2d=OFF \
  --cmake_option=-DBUILD_opencv_flann=OFF \
  --cmake_option=-DBUILD_opencv_objdetect=OFF \
  --cmake_option=-DBUILD_opencv_photo=OFF \
  --cmake_option=-DBUILD_opencv_video=OFF \
  --cmake_option=-DBUILD_EXAMPLES=OFF \
  --cmake_option=-DBUILD_TESTS=OFF \
  --cmake_option=-DBUILD_PERF_TESTS=OFF
mkdir -p "${out}"
cp "${build}/bin/opencv.js" "${build}/bin/opencv_js.wasm" "${out}/"
cp ./LICENSE "${out}/LICENSE"
emscripten="$(dirname "$(command -v emcc)")"
cp "${emscripten}/LICENSE" "${out}/LICENSE-emscripten"
cp "${emscripten}/system/lib/libc/musl/COPYRIGHT" "${out}/COPYRIGHT-musl"
# CSP で止まる書き方が残っていないこと。
if grep -nE 'new Function\(|[^A-Za-z_.]eval\(' "${out}/opencv.js"; then
  echo "opencv.js uses new Function or eval" >&2
  exit 1
fi
