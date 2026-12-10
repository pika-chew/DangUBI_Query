package query

import (
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const linkRequestEvent = `{"version":"2.0","routeKey":"GET /me/vehicle-link-requests/{requestId}",`

func TestHandleVehicleLinkRequest(t *testing.T) {
	const event = linkRequestEvent + jwtContext +
		`,"pathParameters":{"requestId":"request-1","sub":"customer-2"},"queryStringParameters":{"sub":"customer-2","requestId":"request-2"},"body":"{\"sub\":\"customer-2\",\"requestId\":\"request-2\"}"}`
	records := map[string]map[string]types.AttributeValue{
		"pending": {
			"status":        &types.AttributeValueMemberS{Value: "PENDING"},
			"updatedAt":     &types.AttributeValueMemberS{Value: "2026-12-09T00:00:00.000Z"},
			"publicId":      &types.AttributeValueMemberS{Value: "stale-vehicle"},
			"failureReason": &types.AttributeValueMemberS{Value: "stale-reason"},
		},
		"processed": {
			"status":        &types.AttributeValueMemberS{Value: "PROCESSED"},
			"publicId":      &types.AttributeValueMemberS{Value: "vehicle-1"},
			"failureReason": &types.AttributeValueMemberS{Value: "stale-reason"},
			"requestId":     &types.AttributeValueMemberS{Value: "stored-request-id"},
			"vehicleId":     &types.AttributeValueMemberS{Value: "private-vehicle"},
		},
		"limited": {
			"status":        &types.AttributeValueMemberS{Value: "LINK_FAILED"},
			"failureReason": &types.AttributeValueMemberS{Value: "VEHICLE_LIMIT_EXCEEDED"},
			"publicId":      &types.AttributeValueMemberS{Value: "stale-vehicle"},
		},
		"unavailable": {
			"status":        &types.AttributeValueMemberS{Value: "LINK_FAILED"},
			"failureReason": &types.AttributeValueMemberS{Value: "NO_AVAILABLE_VEHICLE"},
		},
		"invalidStatus": {
			"status": &types.AttributeValueMemberS{Value: "UNKNOWN"},
		},
		"invalidSuccess": {
			"status": &types.AttributeValueMemberS{Value: "PROCESSED"},
		},
		"invalidFailure": {
			"status":        &types.AttributeValueMemberS{Value: "LINK_FAILED"},
			"failureReason": &types.AttributeValueMemberS{Value: "internal error"},
		},
	}
	for _, tt := range []struct {
		name   string
		item   map[string]types.AttributeValue
		err    error
		status int
		body   string
	}{
		{"pending", records["pending"], nil, http.StatusOK,
			`{"requestId":"request-1","status":"PENDING","updatedAt":"2026-12-09T00:00:00.000Z"}`},
		{"processed", records["processed"], nil, http.StatusOK,
			`{"requestId":"request-1","status":"PROCESSED","publicId":"vehicle-1"}`},
		{"vehicle limit exceeded", records["limited"], nil, http.StatusOK,
			`{"requestId":"request-1","status":"LINK_FAILED","failureReason":"VEHICLE_LIMIT_EXCEEDED"}`},
		{"vehicle unavailable", records["unavailable"], nil, http.StatusOK,
			`{"requestId":"request-1","status":"LINK_FAILED","failureReason":"NO_AVAILABLE_VEHICLE"}`},
		{"missing in caller's partition", nil, nil, http.StatusNotFound, `{"code":"REQUEST_NOT_FOUND"}`},
		{"invalid status", records["invalidStatus"], nil, http.StatusInternalServerError, `{"code":"INTERNAL_ERROR"}`},
		{"processed without vehicle", records["invalidSuccess"], nil, http.StatusInternalServerError, `{"code":"INTERNAL_ERROR"}`},
		{"unexpected failure reason", records["invalidFailure"], nil, http.StatusInternalServerError, `{"code":"INTERNAL_ERROR"}`},
		{"DynamoDB error", nil, errors.New("DynamoDB unavailable"), http.StatusInternalServerError, `{"code":"INTERNAL_ERROR"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			h := Handler{store: vehicleStore{tableName: "customer-read-model", client: stubDynamoReader{
				getItem: func(input *dynamodb.GetItemInput) (*dynamodb.GetItemOutput, error) {
					calls++
					want := map[string]types.AttributeValue{
						"pk": &types.AttributeValueMemberS{Value: "USER#customer-1"},
						"sk": &types.AttributeValueMemberS{Value: "REQUEST#request-1"},
					}
					if !reflect.DeepEqual(input.Key, want) || aws.ToString(input.TableName) != "customer-read-model" ||
						!aws.ToBool(input.ConsistentRead) {
						t.Fatalf("unexpected link request read: %+v", input)
					}
					return &dynamodb.GetItemOutput{Item: tt.item}, tt.err
				},
			}}}
			assertHandlerResponse(t, h, event, tt.status, tt.body)
			if calls != 1 {
				t.Fatalf("GetItem calls = %d, want 1", calls)
			}
		})
	}
}

func TestHandleVehicleLinkRequestRejectsInvalidInputBeforeReading(t *testing.T) {
	assertHandlerResponse(t, Handler{}, linkRequestEvent+`"pathParameters":{"requestId":"request-1"}}`,
		http.StatusUnauthorized, `{"code":"UNAUTHORIZED"}`)
	assertHandlerResponse(t, Handler{}, linkRequestEvent+jwtContext+`,"queryStringParameters":{"requestId":"request-1"}}`,
		http.StatusBadRequest, `{"code":"INVALID_REQUEST_ID"}`)
	for _, id := range []string{"", " ", strings.Repeat("a", 129)} {
		event := linkRequestEvent + jwtContext + `,"pathParameters":{"requestId":"` + id + `"}}`
		assertHandlerResponse(t, Handler{}, event, http.StatusBadRequest, `{"code":"INVALID_REQUEST_ID"}`)
	}
}
