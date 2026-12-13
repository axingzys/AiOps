
# Java 17 Attach tooling is supplied by the platform, independently of the
# business image. The stage has its own pinned supplier and offline Arthas.
FROM eclipse-temurin:17-jdk-jammy@sha256:76751c16a2a07ec0960e659a2603491f8c79d95592173f6c0df8bf8ebab257cc AS java17-tools
COPY plugins/kubernetes/resources/arthas/arthas-bin.tar /tmp/arthas-bin.tar
RUN mkdir -p /bundle/arthas /out && \
    jlink --module-path /opt/java/openjdk/jmods --add-modules ALL-MODULE-PATH --strip-debug --compress=2 --no-man-pages --no-header-files --output /bundle/runtime && \
    tar --exclude='._*' --exclude='*/._*' -xf /tmp/arthas-bin.tar --strip-components=1 -C /bundle/arthas && \
    cd /bundle && find runtime arthas -type f -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS && \
    tar --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner -cf - . | gzip -n > /out/java17-linux-amd64.tar.gz && \
    digest=$(sha256sum /out/java17-linux-amd64.tar.gz | cut -d' ' -f1) && size=$(du -sb /bundle | cut -f1) && \
    version=$(sed -n 's/^JAVA_VERSION="\(.*\)"/\1/p' /opt/java/openjdk/release) && \
    printf '{"schemaVersion":1,"javaMajor":17,"javaVersion":"%s","architecture":"amd64","os":"linux","libc":"glibc","archive":"java17-linux-amd64.tar.gz","sha256":"%s","unpackedBytes":%s,"arthasVersion":"4.0.2"}\n' "$version" "$digest" "$size" > /out/java17-linux-amd64.json

# Build stage
FROM docker.m.daocloud.io/library/golang:1.25.7-bookworm@sha256:564e366a28ad1d70f460a2b97d1d299a562f08707eb0ecb24b659e5bd6c108e1 AS builder
# 设置 Go 环境变量
ENV GOPROXY=https://goproxy.cn,https://mirrors.aliyun.com/goproxy/,direct \
    GO111MODULE=on \
    GOSUMDB=sum.golang.org \
    CGO_ENABLED=0 \
    GOOS=linux
# Install build dependencies
# RUN apk add --no-cache git make

# Set working directory
WORKDIR /build

# Copy module files first so dependency download can be cached across source changes.
COPY go.mod go.sum ./
RUN mkdir -p plugins/kubernetes
COPY plugins/kubernetes/go.mod ./plugins/kubernetes/go.mod
RUN go mod download

# Copy source code
COPY . .
# Build the application and Linux agent bundles
ARG GO_BUILD_PARALLELISM=2
RUN mkdir -p /build/agent-bundles && \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -mod=readonly -p=${GO_BUILD_PARALLELISM} -a -installsuffix cgo -o /build/agent-bundles/opshub-agent-linux-amd64 ./cmd/agent && \
    CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -mod=readonly -p=${GO_BUILD_PARALLELISM} -a -installsuffix cgo -o /build/agent-bundles/opshub-agent-linux-arm64 ./cmd/agent && \
    CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -mod=readonly -p=${GO_BUILD_PARALLELISM} -a -installsuffix cgo -o /build/agent-bundles/opshub-agent-windows-amd64 ./cmd/agent && \
    CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -mod=readonly -p=${GO_BUILD_PARALLELISM} -a -installsuffix cgo -o /build/agent-bundles/opshub-agent-windows-arm64 ./cmd/agent && \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -mod=readonly -p=${GO_BUILD_PARALLELISM} -ldflags="-s -w" -o /build/agent-bundles/opshub-site-gateway-linux-amd64 ./cmd/site-gateway && \
    CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -mod=readonly -p=${GO_BUILD_PARALLELISM} -ldflags="-s -w" -o /build/agent-bundles/opshub-site-gateway-linux-arm64 ./cmd/site-gateway && \
    python3 scripts/build-windows-site-gateway.py /build/agent-bundles "${GO_BUILD_PARALLELISM}" && \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -mod=readonly -p=${GO_BUILD_PARALLELISM} -a -installsuffix cgo -o /build/opshub main.go && \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -mod=readonly -p=${GO_BUILD_PARALLELISM} -ldflags="-s -w" -o /build/arthas-client-linux-amd64 ./cmd/arthas-client && \
    sha256sum /build/arthas-client-linux-amd64 | cut -d" " -f1 > /build/arthas-client-linux-amd64.sha256

# Runtime stage
FROM docker.m.daocloud.io/library/alpine:latest@sha256:eec07b1589444cb1a028ea36ddeb711cd188b2d99ba02d13e133e8bfd65af8bc
RUN apk add --no-cache chromium

# Install ca-certificates, tzdata, database backup clients and kubectl
ARG ALPINE_MIRROR=https://mirrors.aliyun.com/alpine
RUN sed -i "s#https://dl-cdn.alpinelinux.org/alpine#${ALPINE_MIRROR}#g" /etc/apk/repositories && \
    apk --no-cache add ca-certificates tzdata curl mariadb-client postgresql-client font-noto-cjk font-dejavu && \
    curl -fsSL -o /usr/local/bin/kubectl "https://dl.k8s.io/release/v1.29.0/bin/linux/amd64/kubectl" && \
    echo "0e03ab096163f61ab610b33f37f55709d3af8e16e4dcc1eb682882ef80f96fd5  /usr/local/bin/kubectl" | sha256sum -c - && \
    chmod +x /usr/local/bin/kubectl && \
    kubectl version --client=true

RUN apk add --no-cache python3 && apk add --no-cache --virtual .opshub-vpn-build py3-pip && \
    python3 -m pip install --no-cache-dir --only-binary=:all: --target /opt/opshub-vpn \
      'asyncssh==2.24.2' 'cryptography==50.0.2' 'pyOpenSSL==26.4.0' && \
    apk del .opshub-vpn-build

# Set timezone
ENV TZ=Asia/Shanghai

WORKDIR /app

# Copy the binary from builder
COPY --from=builder /build/opshub .
COPY --from=builder /build/agent-bundles ./agent-bundles
COPY --from=java17-tools /out ./diagnostic-bundles
COPY --from=builder /build/arthas-client-linux-amd64 /build/arthas-client-linux-amd64.sha256 ./diagnostic-bundles/

# Copy config template as default config
COPY config/config.yaml.example config/config.yaml

# Create logs and data directories
RUN mkdir -p logs data/prometheus/file_sd data/terminal-recordings

# Expose port
EXPOSE 9876

# Run the application
CMD ["./opshub", "server"]
