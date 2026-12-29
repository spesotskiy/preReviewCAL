FROM golang:1.24-bookworm AS builder
WORKDIR /src
COPY main.go ./
RUN go mod init jira-mock && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /jira-mock .

FROM scratch
COPY --from=builder /jira-mock /jira-mock
COPY issues.json /data/issues.json
WORKDIR /data
EXPOSE 8090
ENTRYPOINT ["/jira-mock"]
