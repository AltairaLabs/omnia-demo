# Build context: repo root. Build with:
#   docker build -f services/demo-actions/Dockerfile -t omnia-demo-demo-actions:dev .
#
# The demo actions service plus what its snippets call: kubectl (pinned to the
# demo cluster's minor), jq, curl, bash, and hack/publish-document.sh as
# `publish-document`, in its in-cluster mode.
FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY services/demo-actions services/demo-actions
ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} GOWORK=off \
    go build -o /out/demo-actions ./services/demo-actions

FROM alpine:3.21
ARG TARGETARCH=amd64
ARG KUBECTL_VERSION=v1.36.6
RUN apk add --no-cache bash curl jq ca-certificates tini && \
    curl -fsSLo /usr/local/bin/kubectl "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/${TARGETARCH}/kubectl" && \
    curl -fsSLo /tmp/kubectl.sha256 "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/${TARGETARCH}/kubectl.sha256" && \
    echo "$(cat /tmp/kubectl.sha256)  /usr/local/bin/kubectl" | sha256sum -c - && \
    chmod +x /usr/local/bin/kubectl && rm /tmp/kubectl.sha256
COPY --from=build /out/demo-actions /usr/local/bin/demo-actions
COPY hack/publish-document.sh /usr/local/bin/publish-document
ENV PUBLISH_IN_CLUSTER=1
USER 65532:65532
# tini as PID 1 reaps what a killed snippet leaves behind.
ENTRYPOINT ["/sbin/tini", "--", "/usr/local/bin/demo-actions"]
