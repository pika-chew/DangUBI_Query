FROM --platform=$BUILDPLATFORM golang:1.25 AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/query/ ./cmd/query/
COPY internal/query/ ./internal/query/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -tags lambda.norpc -trimpath -o /out/query ./cmd/query

FROM public.ecr.aws/lambda/provided:al2023
COPY --from=build /out/query /var/task/query
ENTRYPOINT ["/var/task/query"]
