# DangUBI Query

Cognito로 로그인한 고객이 연결된 차량과 점수, 운전 이벤트, 차량 등록 요청 상태를 조회하는 Go AWS Lambda입니다. API Gateway HTTP API에서 받은 payload 2.0 이벤트를 처리하고, Sync가 DynamoDB에 반영한 조회 데이터를 읽습니다.

## 조회 API

| 메서드와 경로 | 응답 |
| --- | --- |
| `GET /me/vehicles` | 내 차량 목록 `{ "vehicles": [...] }` |
| `GET /me/vehicles/{publicId}/score` | 차량의 최신 점수 리포트 |
| `GET /me/vehicles/{publicId}/score-reports` | 날짜별 점수 이력 `{ "reports": [...], "nextToken": "..." }` |
| `GET /me/vehicles/{publicId}/events` | 운전 이벤트 목록 `{ "events": [...], "nextToken": "..." }` |
| `GET /me/vehicles/{publicId}/events/{eventId}` | 운전 이벤트 상세 |
| `GET /me/vehicle-link-requests/{requestId}` | 내 차량 등록 요청 상태 |

API Gateway의 Cognito JWT authorizer가 토큰과 `customer-scores/read` 스코프를 검증하도록 구성합니다. Lambda는 `requestContext.authorizer.jwt.claims.sub`를 고객 ID로 사용하며, 해당 클레임이 없으면 `401 UNAUTHORIZED`를 반환합니다. 차량별 조회는 DynamoDB에서 본인의 차량 연결을 확인한 뒤 진행합니다. 등록 요청 상태는 본인의 `sub`에 해당하는 파티션에서 읽습니다.

### 내 차량 목록 응답

각 차량의 `publicId`와 `linkedAt`을 반환합니다. 차종(`vehicleModel`)과 차량번호(`plateNumber`)는 선택 문자열이며, 값이 없는 필드는 각각 생략합니다.

```json
{
  "vehicles": [
    {
      "publicId": "vehicle-1",
      "linkedAt": "2026-12-09T09:30:00Z",
      "vehicleModel": "아반떼",
      "plateNumber": "12가3456"
    },
    {
      "publicId": "vehicle-2",
      "linkedAt": "2026-12-08T09:30:00Z"
    }
  ]
}
```

### 이력 조회와 응답 규칙

- 점수 이력과 이벤트 목록은 최신순입니다. 선택 항목인 `from`과 `to`는 양끝을 포함하는 KST 날짜(`YYYY-MM-DD`)입니다. 점수 이력은 리포트 생성일, 이벤트 목록은 이벤트 시작 시각을 기준으로 필터링합니다.
- `limit`의 기본값은 **20건**, 허용 범위는 **1~100건**입니다. 응답에 `nextToken`이 있으면 같은 차량과 날짜 조건에 토큰을 붙여 다음 페이지를 요청합니다. 이력이 없으면 해당 목록은 빈 배열입니다.
- 최신 리포트가 없으면 `404 SCORE_NOT_FOUND`입니다. 리포트가 있고 아직 점수가 산출되지 않았다면 `200`과 함께 `score: null`을 반환합니다.
- `reportId`와 `eventId`는 JavaScript의 안전한 정수 범위를 넘는 ID도 보존할 수 있도록 JSON 문자열로 반환합니다.

## DynamoDB 데이터 계약

`pk`와 `sk`가 모두 문자열인 테이블을 사용합니다. 차량 공개 ID는 `publicId`이며, 프라이빗 시스템의 가명 VIN은 응답에 포함하지 않습니다.

| 조회 데이터 | `pk` | `sk` |
| --- | --- | --- |
| 사용자와 차량의 연결 | `USER#<sub>` | `LINK#<publicId>` |
| 차량 최신 점수 | `VEHICLE#<publicId>` | `SCORE#LATEST` |
| 차량 점수 이력 | `VEHICLE#<publicId>` | `REPORT#<reportDate>#<reportId>` |
| 차량 이벤트 목록 | `VEHICLE#<publicId>` | `EVENT#<startedAt>#<eventId>` |
| 차량 이벤트 상세 | `VEHICLE#<publicId>` | `EVENT_ID#<eventId>` |
| 차량 등록 요청 상태 | `USER#<sub>` | `REQUEST#<requestId>` |

차량 연결 항목에는 `vehicleModel`과 `plateNumber`가 선택 문자열 속성으로 저장됩니다.

정렬 키의 `reportId`와 `eventId`는 앞을 0으로 채운 20자리 숫자입니다. 이벤트 정렬 키의 `startedAt`은 UTC 밀리초 형식(`2026-12-09T00:00:00.000Z`)입니다.

**Sync 연동이 남은 항목**은 이벤트 상세와 차량 등록 요청 상태입니다. Query는 각각 `EVENT_ID#<eventId>`와 `REQUEST#<requestId>` 항목을 읽도록 구현되어 있습니다. 해당 항목이 발행되기 전에는 `404 EVENT_NOT_FOUND` 또는 `404 REQUEST_NOT_FOUND`를 반환합니다. 등록 요청의 검토용 상태는 `PENDING`, `PROCESSED`, `LINK_FAILED`이며, 성공에는 `publicId`, 실패에는 `failureReason`을 반환합니다. [DangUBI Sync](https://github.com/pika-chew/DangUBI_Sync)

## 로컬 테스트와 이미지 빌드

Go 1.25와 Docker Buildx를 사용합니다. Go 테스트는 DynamoDB 대역과 Sync writer로 생성한 [테스트 데이터](internal/query/testdata/sync_read_model.json)를 사용합니다.

```bash
go test ./...
go vet ./...
docker buildx build --platform linux/arm64 --provenance=false --load -t dangubi-query:local .
```

빌드한 이미지가 시작되는지 확인하려면 로컬 Lambda 런타임 에뮬레이터를 실행합니다.

```bash
docker run --rm -p 127.0.0.1:9000:8080 \
  -e CUSTOMER_SCORE_TABLE_NAME=local \
  -e AWS_REGION=ap-northeast-2 \
  -e AWS_EC2_METADATA_DISABLED=true \
  --entrypoint /usr/local/bin/aws-lambda-rie \
  dangubi-query:local /var/task/query
```

다른 터미널에서 `sub`가 없는 이벤트를 보내면 응답의 `statusCode`가 `401`인지 확인할 수 있습니다. 이 요청은 DynamoDB를 호출하기 전에 거절됩니다.

```bash
curl -sS -H 'Content-Type: application/json' \
  -d '{"version":"2.0","routeKey":"GET /me/vehicles"}' \
  http://127.0.0.1:9000/2015-03-31/functions/function/invocations
```

## 배포

Lambda에는 `CUSTOMER_SCORE_TABLE_NAME`으로 조회 테이블 이름을 전달합니다. Lambda와 Sync의 `SYNC_DYNAMODB_TABLE`은 같은 테이블을 가리켜야 합니다. 실행 역할에는 해당 테이블의 `dynamodb:GetItem`과 `dynamodb:Query` 권한이 필요합니다.

개발 환경 설정은 **서울 리전(`ap-northeast-2`), `arm64`, 메모리 128MB, 타임아웃 10초**입니다. 배포 시 조회 전용 private ECR에 이미지를 푸시하고, [DangUBI Infra](https://github.com/pika-chew/DangUBI_Infra)의 `customer_score_query_image_uri`에 `repository@sha256:…` 형식의 URI를 지정합니다. 개발 환경에 연결하기 전 Terraform에서 `pk`/`sk` 테이블, 조회 권한, 위 GET 라우트와 ECR 설정을 맞춰야 합니다.

## 디렉터리

- [`cmd/query/`](cmd/query/) — AWS 설정과 DynamoDB 클라이언트를 준비하는 Lambda 진입점
- [`internal/query/`](internal/query/) — API 핸들러, DynamoDB 조회, 페이지네이션과 테스트
- [`Dockerfile`](Dockerfile) — Go 실행 파일을 빌드해 Lambda용 Amazon Linux 2023 이미지에 패키징
