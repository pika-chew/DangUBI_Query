FROM --platform=$BUILDPLATFORM golang:1.25 AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY main.go handler.go dynamodb_reader.go history_page.go score_reports.go vehicle_events.go vehicle_link_requests.go ./
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -tags lambda.norpc -trimpath -o /out/query .

FROM public.ecr.aws/lambda/provided:al2023
COPY --from=build /out/query /var/task/query
ENTRYPOINT ["/var/task/query"]
