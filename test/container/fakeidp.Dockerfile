FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/fakeidp ./test/fakeidp

FROM node:24-bookworm-slim
COPY --from=build /out/fakeidp /usr/local/bin/fakeidp
EXPOSE 9999
ENTRYPOINT ["/usr/local/bin/fakeidp"]
CMD ["--addr", "0.0.0.0:9999", "--issuer", "http://fakeidp:9999", "--client-id", "row37-client", "--users", "row37-a:row37-a@example.test:Row37A,row37-b:row37-b@example.test:Row37B,row37-c:row37-c@example.test:Row37C,row37-admin:row37-admin@example.test:Row37Admin"]
