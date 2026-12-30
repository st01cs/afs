FROM --platform=$BUILDPLATFORM golang:1.25 AS build
WORKDIR /src
COPY go.mod *.go ./
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -o /afs . && mkdir /data

FROM scratch
COPY --from=build /afs /afs
COPY --from=build --chown=65532:65532 /data /data
USER 65532:65532
ENV AFS_DATA_DIR=/data
EXPOSE 8080
ENTRYPOINT ["/afs"]
