# kuchiyose のサーバーのコンテナ。
#
# - ビルド: 公式の Go のイメージ。実行: distroless の static(nonroot)。どちらもダイジェストで固定する。
#   版を上げるときは、公開から 7 日以上たったダイジェストを選ぶ。
# - 読み取り専用のファイルシステムで動く。書くのはデータのボリューム(/data)だけ。
#   例: docker run --read-only -v <データのフォルダー>:/data -e KUCHIYOSE_TRUSTED_PROXIES=... ...
# - 先頭に "# syntax=" は書かない(書くと、固定していないビルド用のイメージを取りにいくため)。

# golang:1.27.5-trixie(go.mod の toolchain と同じ版)
FROM golang:1.27.5-trixie@sha256:0927a69e8e51ee2a7c8a9eebd81faf0dc9b363f3192a7e84f8c9b41635565f3c AS build

# GOTOOLCHAIN=local: イメージの Go の版が go.mod と違えば、別の版を取りにいかずに止める。
ENV CGO_ENABLED=0 \
    GOTOOLCHAIN=local \
    GOFLAGS=-trimpath

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY cmd ./cmd
COPY internal ./internal
# Web の外の部品(internal/web/thirdparty/manifest.json)を取ってきて、SHA-256 を確かめる。合わなければここで止まる。
# 一覧の release: のファイル(このリポジトリの CI で作った OpenCV.js)は、RELEASE_REPO(<持ち主>/<名前>)の
# GitHub のリリースから取る。一覧に release: のファイルがあるのに渡さなければ、ここで止まる。
ARG RELEASE_REPO=
RUN go run ./cmd/fetchassets -release-repo="${RELEASE_REPO}"
# アプリの版(「このアプリについて」と、情報源に名乗る User-Agent に入る)。
ARG VERSION=dev
RUN go build -ldflags="-s -w -buildid= -X main.version=${VERSION}" -o /out/kuchiyose ./cmd/kuchiyose \
 && mkdir -p /out/data

# gcr.io/distroless/static-debian13:nonroot
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5

COPY --from=build /out/kuchiyose /kuchiyose
# ボリュームを付ける場所。ボリュームを付けなければ、読み取り専用のファイルシステムでは書けずに起動を止める。
COPY --from=build --chown=65532:65532 /out/data /data

ENV KUCHIYOSE_DATA_DIR=/data \
    KUCHIYOSE_LISTEN=:8080

USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/kuchiyose"]
