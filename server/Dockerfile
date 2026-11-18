# The Lookout server image. One binary runs the api, worker and migrate
# commands; pass the command as the container's arguments.
#
# The build stage runs on the build host's platform and cross-compiles, so
# multi-platform builds don't need emulation.
FROM --platform=$BUILDPLATFORM golang:1.27.4-trixie@sha256:b54b2639de8c1bfe538ec5ffc45f29b1932235ac5f6d63c059853646677112d9 AS build
WORKDIR /src
# go-licenses writes the third-party notices the image ships. mise.toml pins
# the same version for `mise run notices`; `mise run lint` checks they match.
ARG GO_LICENSES_VERSION=v2.0.1
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go install "github.com/google/go-licenses/v2@${GO_LICENSES_VERSION}"
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath \
      -ldflags "-s -w -X github.com/JoshSLawrence/lookout-v3/server/internal/version.Version=${VERSION}" \
      -o /out/lookout ./cmd/lookout
# The licences of every package the binary links, for the same target, so
# the notices always match the binary they ship with.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    notices/generate.sh > /out/THIRD_PARTY_NOTICES

FROM gcr.io/distroless/static-debian13:nonroot@sha256:aafe993665bf6200db38a02c11a9351e782a84b6a45e7f33b6695638c88e3931
COPY --from=build /out/lookout /usr/local/bin/lookout
COPY --from=build /out/THIRD_PARTY_NOTICES /usr/share/doc/lookout/THIRD_PARTY_NOTICES
# Numeric, the distroless nonroot user, so Kubernetes' runAsNonRoot can
# check it without a passwd lookup.
USER 65532:65532
EXPOSE 8081 8082
ENTRYPOINT ["/usr/local/bin/lookout"]
CMD ["api"]
