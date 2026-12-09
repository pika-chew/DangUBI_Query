package query

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func TestHandleScoreReportPages(t *testing.T) {
	const cursorKey = "REPORT#2026-12-09#00000000000000000042"
	startKey := map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: "VEHICLE#vehicle-1"},
		"sk": &types.AttributeValueMemberS{Value: cursorKey},
	}
	wantLink := map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: "USER#customer-1"},
		"sk": &types.AttributeValueMemberS{Value: "LINK#vehicle-1"},
	}
	wantConditions := map[string]types.AttributeValue{
		":vehicle": &types.AttributeValueMemberS{Value: "VEHICLE#vehicle-1"},
		":start":   &types.AttributeValueMemberS{Value: "REPORT#2026-12-01#"},
		":end":     &types.AttributeValueMemberS{Value: "REPORT#2026-12-09#99999999999999999999"},
	}

	var operations []string
	h := Handler{store: vehicleStore{tableName: "customer-read-model", client: stubDynamoReader{
		getItem: func(input *dynamodb.GetItemInput) (*dynamodb.GetItemOutput, error) {
			operations = append(operations, "GetItem")
			if !reflect.DeepEqual(input.Key, wantLink) || !aws.ToBool(input.ConsistentRead) {
				t.Fatalf("unexpected ownership check: %+v", input)
			}
			return &dynamodb.GetItemOutput{Item: vehicleLink("vehicle-1")}, nil
		},
		query: func(input *dynamodb.QueryInput) (*dynamodb.QueryOutput, error) {
			operations = append(operations, "Query")
			if aws.ToString(input.TableName) != "customer-read-model" ||
				aws.ToString(input.KeyConditionExpression) != "#pk = :vehicle AND #sk BETWEEN :start AND :end" ||
				!reflect.DeepEqual(input.ExpressionAttributeNames, map[string]string{"#pk": "pk", "#sk": "sk"}) ||
				!reflect.DeepEqual(input.ExpressionAttributeValues, wantConditions) ||
				input.ScanIndexForward == nil || aws.ToBool(input.ScanIndexForward) || aws.ToInt32(input.Limit) != 1 {
				t.Fatalf("unexpected report query: %+v", input)
			}
			switch len(operations) {
			case 2:
				if len(input.ExclusiveStartKey) != 0 {
					t.Fatalf("first page has unexpected start key: %v", input.ExclusiveStartKey)
				}
				return &dynamodb.QueryOutput{
					Items: []map[string]types.AttributeValue{{
						"reportId":   &types.AttributeValueMemberN{Value: "42"},
						"reportDate": &types.AttributeValueMemberS{Value: "2026-12-09"},
						"score":      &types.AttributeValueMemberNULL{Value: true},
						"penalty":    &types.AttributeValueMemberN{Value: "10"},
						"vehicleId":  &types.AttributeValueMemberS{Value: "private-vehicle"},
					}},
					LastEvaluatedKey: startKey,
				}, nil
			case 4:
				if !reflect.DeepEqual(input.ExclusiveStartKey, startKey) {
					t.Fatalf("second page start key = %v, want %v", input.ExclusiveStartKey, startKey)
				}
				return &dynamodb.QueryOutput{Items: []map[string]types.AttributeValue{{
					"reportId":   &types.AttributeValueMemberN{Value: "37"},
					"reportDate": &types.AttributeValueMemberS{Value: "2026-12-01"},
					"score":      &types.AttributeValueMemberN{Value: "88.4"},
				}}}, nil
			default:
				t.Fatalf("unexpected call order: %v", operations)
				return nil, nil
			}
		},
	}}}
	event := `{"version":"2.0","routeKey":"GET /me/vehicles/{publicId}/score-reports",` + jwtContext +
		`,"pathParameters":{"publicId":"vehicle-1"},"queryStringParameters":{"from":"2026-12-01","to":"2026-12-09","limit":"1","sub":"customer-2"}}`
	var request events.APIGatewayV2HTTPRequest
	if err := json.Unmarshal([]byte(event), &request); err != nil {
		t.Fatal(err)
	}
	first, err := h.Handle(t.Context(), request)
	if err != nil || first.StatusCode != http.StatusOK {
		t.Fatalf("first page = %+v, error = %v", first, err)
	}
	var body struct {
		Reports   json.RawMessage `json:"reports"`
		NextToken string          `json:"nextToken"`
	}
	if err := json.Unmarshal([]byte(first.Body), &body); err != nil {
		t.Fatal(err)
	}
	if string(body.Reports) != `[{"reportId":"42","reportDate":"2026-12-09","score":null}]` || body.NextToken == "" {
		t.Fatalf("unexpected first page body: %s", first.Body)
	}

	request.QueryStringParameters["nextToken"] = body.NextToken
	second, err := h.Handle(t.Context(), request)
	if err != nil || second.StatusCode != http.StatusOK ||
		second.Body != `{"reports":[{"reportId":"37","reportDate":"2026-12-01","score":88.4}]}` {
		t.Fatalf("second page = %+v, error = %v", second, err)
	}
	if want := []string{"GetItem", "Query", "GetItem", "Query"}; !reflect.DeepEqual(operations, want) {
		t.Fatalf("operations = %v, want %v", operations, want)
	}

	otherVehicleEvent := `{"version":"2.0","routeKey":"GET /me/vehicles/{publicId}/score-reports",` + jwtContext +
		`,"pathParameters":{"publicId":"vehicle-2"},"queryStringParameters":{"from":"2026-12-01","to":"2026-12-09","nextToken":"` + body.NextToken + `"}}`
	assertHandlerResponse(t, Handler{}, otherVehicleEvent, http.StatusBadRequest, `{"code":"INVALID_NEXT_TOKEN"}`)

	changedRangeEvent := `{"version":"2.0","routeKey":"GET /me/vehicles/{publicId}/score-reports",` + jwtContext +
		`,"pathParameters":{"publicId":"vehicle-1"},"queryStringParameters":{"from":"2026-12-02","to":"2026-12-09","nextToken":"` + body.NextToken + `"}}`
	assertHandlerResponse(t, Handler{}, changedRangeEvent, http.StatusBadRequest, `{"code":"INVALID_NEXT_TOKEN"}`)
}

func TestHandleScoreReportsValidatesQueryBeforeReading(t *testing.T) {
	const eventPrefix = `{"version":"2.0","routeKey":"GET /me/vehicles/{publicId}/score-reports",` + jwtContext +
		`,"pathParameters":{"publicId":"vehicle-1"},"queryStringParameters":`
	for _, tt := range []struct {
		name  string
		query string
		code  string
	}{
		{"invalid date", `{"from":"2026-02-30"}`, "INVALID_DATE_RANGE"},
		{"reversed dates", `{"from":"2026-12-09","to":"2026-12-01"}`, "INVALID_DATE_RANGE"},
		{"invalid format", `{"to":"2026-12-9"}`, "INVALID_DATE_RANGE"},
		{"zero limit", `{"limit":"0"}`, "INVALID_LIMIT"},
		{"over maximum limit", `{"limit":"101"}`, "INVALID_LIMIT"},
		{"malformed token", `{"nextToken":"???!"}`, "INVALID_NEXT_TOKEN"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assertHandlerResponse(t, Handler{}, eventPrefix+tt.query+`}`, http.StatusBadRequest, `{"code":"`+tt.code+`"}`)
		})
	}
}

func TestHandleScoreReportsEmptyAndErrorResponses(t *testing.T) {
	event := `{"version":"2.0","routeKey":"GET /me/vehicles/{publicId}/score-reports",` + jwtContext +
		`,"pathParameters":{"publicId":"vehicle-1"}}`
	for _, tt := range []struct {
		name      string
		link      map[string]types.AttributeValue
		readError error
		status    int
		body      string
	}{
		{"empty history", vehicleLink("vehicle-1"), nil, http.StatusOK, `{"reports":[]}`},
		{"unlinked vehicle", nil, nil, http.StatusNotFound, `{"code":"VEHICLE_NOT_FOUND"}`},
		{"DynamoDB failure", vehicleLink("vehicle-1"), errors.New("DynamoDB unavailable"), http.StatusInternalServerError, `{"code":"INTERNAL_ERROR"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := Handler{store: vehicleStore{client: stubDynamoReader{
				getItem: func(*dynamodb.GetItemInput) (*dynamodb.GetItemOutput, error) {
					return &dynamodb.GetItemOutput{Item: tt.link}, nil
				},
				query: func(input *dynamodb.QueryInput) (*dynamodb.QueryOutput, error) {
					if tt.link == nil {
						t.Fatal("queried score reports for a vehicle outside the customer's links")
					}
					if aws.ToInt32(input.Limit) != 20 {
						t.Fatalf("default limit = %d, want 20", aws.ToInt32(input.Limit))
					}
					return &dynamodb.QueryOutput{}, tt.readError
				},
			}}}
			assertHandlerResponse(t, h, event, tt.status, tt.body)
		})
	}
}
