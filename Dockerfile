FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN go build -trimpath -ldflags "-s -w" -o /out/forgelink ./cmd/forgelink

FROM alpine:3.20
RUN adduser -D -H forgelink && mkdir -p /var/lib/forgelink && chown -R forgelink:forgelink /var/lib/forgelink
USER forgelink
WORKDIR /app
COPY --from=build /out/forgelink /usr/local/bin/forgelink
COPY api/openapi.yaml /app/api/openapi.yaml
COPY schema/forgelink.schema.json /app/schema/forgelink.schema.json
EXPOSE 8080
ENTRYPOINT ["forgelink"]
