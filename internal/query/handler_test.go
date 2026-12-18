package query

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func TestHandleRejectsMissingSub(t *testing.T) {
	for _, tt := range []struct {
		name           string
		requestContext string
	}{
		{"missing authorizer", `{}`},
		{"missing JWT", `{"authorizer":{}}`},
		{"missing sub", `{"authorizer":{"jwt":{"claims":{}}}}`},
		{"blank sub", `{"authorizer":{"jwt":{"claims":{"sub":" "}}}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			event := `{"version":"2.0","routeKey":"GET /me/vehicles","requestContext":` + tt.requestContext + `}`
			assertHandlerResponse(t, Handler{}, event, http.StatusUnauthorized, `{"code":"UNAUTHORIZED"}`)
		})
	}
}

const jwtContext = `"requestContext":{"authorizer":{"jwt":{"claims":{"sub":"customer-1"}}}}`

func TestHandleRejectsInvalidRouteOrPath(t *testing.T) {
	assertHandlerResponse(t, Handler{}, `{"version":"2.0","routeKey":"GET /me/score",`+jwtContext+`}`,
		http.StatusNotFound, `{"code":"ROUTE_NOT_FOUND"}`)
	assertHandlerResponse(t, Handler{}, `{"version":"2.0","routeKey":"GET /me/vehicles/{publicId}/score",`+jwtContext+`}`,
		http.StatusBadRequest, `{"code":"INVALID_VEHICLE_ID"}`)
}

func TestHandleRemovedRoutes(t *testing.T) {
	for _, tt := range []struct {
		routeKey string
		path     string
	}{
		{"GET /me/vehicles/{publicId}/events/{eventId}", `{"publicId":"vehicle-1","eventId":"42"}`},
		{"GET /me/vehicle-link-requests/{requestId}", `{"requestId":"request-1"}`},
	} {
		t.Run(tt.routeKey, func(t *testing.T) {
			event := `{"version":"2.0","routeKey":"` + tt.routeKey + `",` + jwtContext + `,"pathParameters":` + tt.path + `}`
			assertHandlerResponse(t, Handler{}, event, http.StatusNotFound, `{"code":"ROUTE_NOT_FOUND"}`)
		})
	}
}

func TestHandleListsCustomerVehicles(t *testing.T) {
	event := `{"version":"2.0","routeKey":"GET /me/vehicles",` + jwtContext +
		`,"queryStringParameters":{"sub":"customer-2"},"body":"{\"sub\":\"customer-2\"}"}`
	withBoth := vehicleLink("vehicle-1")
	withBoth["linkedAt"] = &types.AttributeValueMemberS{Value: "2026-12-09T09:30:00Z"}
	withBoth["vehicleModel"] = &types.AttributeValueMemberS{Value: "아반떼"}
	withBoth["plateNumber"] = &types.AttributeValueMemberS{Value: "12가3456"}
	withModel := vehicleLink("vehicle-2")
	withModel["linkedAt"] = &types.AttributeValueMemberS{Value: "2026-12-08T09:30:00Z"}
	withModel["vehicleModel"] = &types.AttributeValueMemberS{Value: "쏘나타"}
	withPlate := vehicleLink("vehicle-3")
	withPlate["linkedAt"] = &types.AttributeValueMemberS{Value: "2026-12-07T09:30:00Z"}
	withPlate["plateNumber"] = &types.AttributeValueMemberS{Value: "34나5678"}
	legacy := vehicleLink("vehicle-4")
	legacy["linkedAt"] = &types.AttributeValueMemberS{Value: "2026-12-06T09:30:00Z"}
	legacy["sub"] = &types.AttributeValueMemberS{Value: "customer-1"}
	legacy["pk"] = &types.AttributeValueMemberS{Value: "USER#customer-1"}

	tests := []struct {
		name  string
		items []map[string]types.AttributeValue
		want  string
	}{
		{"customer has no vehicles", nil, `{"vehicles":[]}`},
		{"vehicles with mixed optional fields", []map[string]types.AttributeValue{withBoth, withModel, withPlate, legacy},
			`{"vehicles":[{"publicId":"vehicle-1","linkedAt":"2026-12-09T09:30:00Z","vehicleModel":"아반떼","plateNumber":"12가3456"},` +
				`{"publicId":"vehicle-2","linkedAt":"2026-12-08T09:30:00Z","vehicleModel":"쏘나타"},` +
				`{"publicId":"vehicle-3","linkedAt":"2026-12-07T09:30:00Z","plateNumber":"34나5678"},` +
				`{"publicId":"vehicle-4","linkedAt":"2026-12-06T09:30:00Z"}]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := Handler{store: vehicleStore{client: stubDynamoReader{
				query: func(input *dynamodb.QueryInput) (*dynamodb.QueryOutput, error) {
					want := &types.AttributeValueMemberS{Value: "USER#customer-1"}
					if got := input.ExpressionAttributeValues[":user"]; !reflect.DeepEqual(got, want) {
						t.Fatalf("query user key = %v, want %v", got, want)
					}
					return &dynamodb.QueryOutput{Items: tt.items}, nil
				},
			}}}
			assertHandlerResponse(t, h, event, http.StatusOK, tt.want)
		})
	}
}

func TestHandleLatestScore(t *testing.T) {
	event := `{"version":"2.0","routeKey":"GET /me/vehicles/{publicId}/score",` + jwtContext +
		`,"pathParameters":{"publicId":"vehicle-1","sub":"customer-2"},"queryStringParameters":{"sub":"customer-2","publicId":"vehicle-2"},"body":"{\"sub\":\"customer-2\"}"}`
	report := map[string]types.AttributeValue{
		"reportId":    &types.AttributeValueMemberN{Value: "9007199254740993"},
		"reportDate":  &types.AttributeValueMemberS{Value: "2026-12-09"},
		"score":       &types.AttributeValueMemberN{Value: "91.253"},
		"penalty":     &types.AttributeValueMemberNULL{Value: true},
		"scoreChange": &types.AttributeValueMemberN{Value: "-1.75"},
		"vehicleId":   &types.AttributeValueMemberS{Value: "private-id"},
		"today": &types.AttributeValueMemberM{Value: map[string]types.AttributeValue{
			"distanceKm":  &types.AttributeValueMemberN{Value: "24.1"},
			"overspeedKm": &types.AttributeValueMemberN{Value: "0"},
			"accel":       &types.AttributeValueMemberN{Value: "2"},
			"brake":       &types.AttributeValueMemberN{Value: "0"},
			"turn":        &types.AttributeValueMemberN{Value: "1"},
		}},
	}
	unscoredReport := map[string]types.AttributeValue{
		"reportId":   &types.AttributeValueMemberN{Value: "42"},
		"reportDate": &types.AttributeValueMemberS{Value: "2026-12-09"},
		"score":      &types.AttributeValueMemberNULL{Value: true},
	}
	tests := []struct {
		name   string
		linked bool
		item   map[string]types.AttributeValue
		err    error
		status int
		body   string
	}{
		{"linked vehicle", true, report, nil, http.StatusOK,
			`{"publicId":"vehicle-1","reportId":"9007199254740993","reportDate":"2026-12-09","score":91.253,"penalty":null,"scoreChange":-1.75,"today":{"distanceKm":24.1,"overspeedKm":0,"accel":2,"brake":0,"turn":1}}`},
		{"report with null score", true, unscoredReport, nil, http.StatusOK,
			`{"publicId":"vehicle-1","reportId":"42","reportDate":"2026-12-09","score":null,"penalty":null,"scoreChange":null}`},
		{"other customer's vehicle", false, nil, nil, http.StatusNotFound, `{"code":"VEHICLE_NOT_FOUND"}`},
		{"missing report", true, nil, nil, http.StatusNotFound, `{"code":"SCORE_NOT_FOUND"}`},
		{"DynamoDB error", true, nil, errors.New("DynamoDB unavailable"), http.StatusInternalServerError, `{"code":"INTERNAL_ERROR"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			h := Handler{store: vehicleStore{client: stubDynamoReader{
				getItem: func(input *dynamodb.GetItemInput) (*dynamodb.GetItemOutput, error) {
					calls++
					pk, sk := "USER#customer-1", "LINK#vehicle-1"
					if calls == 2 && tt.linked {
						pk, sk = "VEHICLE#vehicle-1", "SCORE#LATEST"
					} else if calls != 1 {
						t.Fatalf("unexpected GetItem call %d", calls)
					}
					want := map[string]types.AttributeValue{
						"pk": &types.AttributeValueMemberS{Value: pk},
						"sk": &types.AttributeValueMemberS{Value: sk},
					}
					if !reflect.DeepEqual(input.Key, want) {
						t.Fatalf("GetItem key = %v, want %v", input.Key, want)
					}
					if calls == 1 && tt.linked {
						return &dynamodb.GetItemOutput{Item: vehicleLink("vehicle-1")}, nil
					}
					return &dynamodb.GetItemOutput{Item: tt.item}, tt.err
				},
			}}}
			assertHandlerResponse(t, h, event, tt.status, tt.body)
			wantCalls := 1
			if tt.linked {
				wantCalls = 2
			}
			if calls != wantCalls {
				t.Fatalf("got %d GetItem calls, want %d", calls, wantCalls)
			}
		})
	}
}

func assertHandlerResponse(t *testing.T, h Handler, event string, status int, body string) {
	t.Helper()
	var request events.APIGatewayV2HTTPRequest
	if err := json.Unmarshal([]byte(event), &request); err != nil {
		t.Fatal(err)
	}
	response, err := h.Handle(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != status || response.Body != body || response.Headers["Content-Type"] != "application/json" {
		t.Fatalf("got %+v, want status %d and JSON body %s", response, status, body)
	}
}
