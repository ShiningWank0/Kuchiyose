#!/bin/bash
# OpenCV.js を CI で作る(.github/workflows/opencv-js.yml から呼ぶ)。手元の機械では動かさない(AGENTS.md の 2)。
#
#   bash tools/opencv-js/ci.sh <作業のフォルダー>
#
# 1. OpenCV の公式のソースを、コミットの SHA で取る(タグがその SHA を指すことも確かめる)。
# 2. emsdk のコンテナ(ダイジェストで固定)の中で、ネットワークを切って 2 回作り、同じものが出ることを確かめる。
#    1 回目は CPU 1 つ・emcc と wasm-opt の並列 1、2 回目は全部の CPU・並列 4 にして、並列の数や順に依らないことも見る。
#    別の機械でも同じものが出ることは、mode: verify(manifest と比べる)で確かめる。
# 3. 合成した写真で、四隅の検出の精度を確かめる。
# 出したものは <作業のフォルダー>/out に置き、SHA-256 を <作業のフォルダー>/SHA256SUMS に書く。
#
# 環境変数: OPENCV_VERSION・OPENCV_COMMIT・EMSDK_IMAGE(workflow で決める)。
set -eu
# パイプの途中(node)の失敗でも止める。
set -o pipefail
: "${OPENCV_VERSION:?}" "${OPENCV_COMMIT:?}" "${EMSDK_IMAGE:?}"
work="$1"
repo="$(cd "$(dirname "$0")/../.." && pwd)"
src="${work}/opencv"
mkdir -p "${work}"

echo "::group::OpenCV ${OPENCV_VERSION} (${OPENCV_COMMIT})"
tagged="$(git ls-remote https://github.com/opencv/opencv.git "refs/tags/${OPENCV_VERSION}^{}" | cut -f1)"
test "${tagged}" = "${OPENCV_COMMIT}" || { echo "tag ${OPENCV_VERSION} points to ${tagged}, not ${OPENCV_COMMIT}" >&2; exit 1; }
rm -rf "${src}"
git init -q "${src}"
git -C "${src}" fetch -q --depth 1 https://github.com/opencv/opencv.git "${OPENCV_COMMIT}"
git -C "${src}" checkout -q FETCH_HEAD
test "$(git -C "${src}" rev-parse HEAD)" = "${OPENCV_COMMIT}"
# 作った時刻を中に書き込まないように、OpenCV のコミットの時刻を使う(CMake の string(TIMESTAMP) が読む)。
epoch="$(git -C "${src}" log -1 --format=%ct)"
echo "::endgroup::"

echo "::group::emsdk image"
docker pull -q "${EMSDK_IMAGE}"
echo "::endgroup::"

for n in 1 2; do
  if [ "${n}" = 1 ]; then
    cpus=(--cpuset-cpus 0) cores=1
  else
    cpus=() cores=4
  fi
  echo "::group::build ${n} (${cpus[*]:-all cpus}, cores ${cores})"
  rm -rf "${work}/out${n}" "${src}/build_js"
  mkdir -p "${work}/out${n}"
  docker run --rm --network none -u "$(id -u):$(id -g)" "${cpus[@]}" \
    -e SOURCE_DATE_EPOCH="${epoch}" -e PYTHONHASHSEED=0 -e EMCC_CORES="${cores}" -e BINARYEN_CORES="${cores}" \
    -v "${src}:/src" -v "${repo}/tools/opencv-js:/tools:ro" -v "${work}/out${n}:/out" \
    -w /src "${EMSDK_IMAGE}" sh /tools/build.sh /out
  (cd "${work}/out${n}" && sha256sum opencv.js opencv_js.wasm LICENSE LICENSE-emscripten COPYRIGHT-musl) > "${work}/sums${n}"
  echo "::endgroup::"
done
cat "${work}/sums1"
if ! diff "${work}/sums1" "${work}/sums2"; then
  echo "the two builds differ" >&2
  for f in opencv.js opencv_js.wasm; do
    cmp -s "${work}/out1/${f}" "${work}/out2/${f}" && continue
    echo "--- ${f}: differing strings" >&2
    diff <(strings -n 8 "${work}/out1/${f}") <(strings -n 8 "${work}/out2/${f}") | head -20 >&2 || true
  done
  exit 1
fi
# 作った機械に依る値(カーネルの版)が入っていないこと(別の機械で作っても同じものが出るように)。
if strings -n 6 "${work}/out1/opencv_js.wasm" | grep -F "$(uname -r)"; then
  echo "opencv_js.wasm contains the kernel version of this machine" >&2
  exit 1
fi
rm -rf "${work}/out"
mv "${work}/out1" "${work}/out"
mv "${work}/sums1" "${work}/SHA256SUMS"
ls -l "${work}/out"

echo "::group::detection test"
node --version
# 検出の JS は拡張子が .js の ES モジュールなので、type: module の置き場所に写して動かす
# (古い node でも読めるように)。opencv.js は CommonJS のまま読む。
t="${work}/jstest"
rm -rf "${t}"
mkdir -p "${t}/internal/web/static/js" "${t}/tools/opencv-js"
cp "${repo}/internal/web/static/js/crop-math.js" "${repo}/internal/web/static/js/crop-detect.js" "${t}/internal/web/static/js/"
cp "${repo}/tools/opencv-js/detect_test.mjs" "${t}/tools/opencv-js/"
echo '{"type":"module"}' > "${t}/package.json"
node "${t}/tools/opencv-js/detect_test.mjs" "${work}/out/opencv.js" | tee "${work}/detect.txt"
echo "::endgroup::"
