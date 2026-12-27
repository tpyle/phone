FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/phone ./cmd/phone
RUN mkdir /out/data

FROM scratch
COPY --from=build /out/phone /phone
# A new volume takes over the owner of this directory.
COPY --from=build --chown=65532:65532 /out/data /data
USER 65532:65532
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/phone", "-addr", ":8080", "-db", "/data/phone.db"]
