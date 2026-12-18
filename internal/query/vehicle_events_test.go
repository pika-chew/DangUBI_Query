package query

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const vehicleEventsRequest = `{"version":"2.0","routeKey":"GET /me/vehicles/{publicId}/events",` + jwtContext +
	`,"pathParameters":{"publicId":"vehicle-1"}}`

func TestHandleVehicleEventPages(t *testing.T) {
	cursorKey := map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: "VEHICLE#vehicle-1"},
		"sk": &types.AttributeValueMemberS{Value: "EVENT#2026-12-09T14:59:59.999Z#00009007199254740993"},
	}
	wantBounds := map[string]types.AttributeValue{
		":vehicle": &types.AttributeValueMemberS{Value: "VEHICLE#vehicle-1"},
		":start":   &types.AttributeValueMemberS{Value: "EVENT#2026-12-08T15:00:00.000Z#"},
		":end":     &types.AttributeValueMemberS{Value: "EVENT#2026-12-09T14:59:59.999Z#99999999999999999999"},
	}
	var operations []string
	h := Handler{store: vehicleStore{client: stubDynamoReader{
		getItem: func(input *dynamodb.GetItemInput) (*dynamodb.GetItemOutput, error) {
			operations = append(operations, "GetItem")
			assertVehicleLinkRead(t, input)
			return &dynamodb.GetItemOutput{Item: vehicleLink("vehicle-1")}, nil
		},
		query: func(input *dynamodb.QueryInput) (*dynamodb.QueryOutput, error) {
			operations = append(operations, "Query")
			if !reflect.DeepEqual(input.ExpressionAttributeValues, wantBounds) ||
				input.ScanIndexForward == nil || aws.ToBool(input.ScanIndexForward) || aws.ToInt32(input.Limit) != 1 {
				t.Fatalf("unexpected events query: %+v", input)
			}
			if len(operations) == 2 {
				if len(input.ExclusiveStartKey) != 0 {
					t.Fatalf("unexpected first-page start key: %v", input.ExclusiveStartKey)
				}
				return &dynamodb.QueryOutput{
					Items: []map[string]types.AttributeValue{eventFixture("9007199254740993", "OVERSPEED",
						"2026-12-09T14:59:59.999Z", "2026-12-09T15:00:00.500Z")},
					LastEvaluatedKey: cursorKey,
				}, nil
			}
			if len(operations) != 4 || !reflect.DeepEqual(input.ExclusiveStartKey, cursorKey) {
				t.Fatalf("unexpected continuation: operations %v, key %v", operations, input.ExclusiveStartKey)
			}
			return &dynamodb.QueryOutput{
				Items: []map[string]types.AttributeValue{eventFixture("7", "ACCEL",
					"2026-12-08T15:00:00.000Z", "2026-12-08T15:00:01.000Z")},
			}, nil
		},
	}}}
	var request events.APIGatewayV2HTTPRequest
	if err := json.Unmarshal([]byte(vehicleEventsRequest), &request); err != nil {
		t.Fatal(err)
	}
	request.QueryStringParameters = map[string]string{
		"from": "2026-12-09", "to": "2026-12-09", "limit": "1", "sub": "customer-2",
	}
	first, err := h.Handle(t.Context(), request)
	if err != nil || first.StatusCode != http.StatusOK {
		t.Fatalf("first page = %+v, error = %v", first, err)
	}
	var body struct {
		Events    json.RawMessage `json:"events"`
		NextToken string          `json:"nextToken"`
	}
	if err := json.Unmarshal([]byte(first.Body), &body); err != nil {
		t.Fatal(err)
	}
	if string(body.Events) != `[{"eventId":"9007199254740993","publicId":"vehicle-1","type":"OVERSPEED","startedAt":"2026-12-09T14:59:59.999Z","endedAt":"2026-12-09T15:00:00.500Z","overspeedKm":0.7}]` ||
		body.NextToken == "" {
		t.Fatalf("unexpected first page: %s", first.Body)
	}

	request.QueryStringParameters["nextToken"] = body.NextToken
	second, err := h.Handle(t.Context(), request)
	if err != nil || second.StatusCode != http.StatusOK ||
		second.Body != `{"events":[{"eventId":"7","publicId":"vehicle-1","type":"ACCEL","startedAt":"2026-12-08T15:00:00.000Z","endedAt":"2026-12-08T15:00:01.000Z"}]}` {
		t.Fatalf("second page = %+v, error = %v", second, err)
	}
	if want := []string{"GetItem", "Query", "GetItem", "Query"}; !reflect.DeepEqual(operations, want) {
		t.Fatalf("operations = %v, want %v", operations, want)
	}

	request.RouteKey = scoreReportsRoute
	response, err := (Handler{}).Handle(t.Context(), request)
	if err != nil || response.StatusCode != http.StatusBadRequest || response.Body != `{"code":"INVALID_NEXT_TOKEN"}` {
		t.Fatalf("events token used for score history: response %+v, error %v", response, err)
	}
}

func TestHandleVehicleEventListMissingLinkOrData(t *testing.T) {
	h := Handler{store: vehicleStore{client: stubDynamoReader{
		getItem: func(input *dynamodb.GetItemInput) (*dynamodb.GetItemOutput, error) {
			assertVehicleLinkRead(t, input)
			return &dynamodb.GetItemOutput{}, nil
		},
	}}}
	assertHandlerResponse(t, h, vehicleEventsRequest, http.StatusNotFound, `{"code":"VEHICLE_NOT_FOUND"}`)

	h.store.client = stubDynamoReader{
		getItem: func(input *dynamodb.GetItemInput) (*dynamodb.GetItemOutput, error) {
			assertVehicleLinkRead(t, input)
			return &dynamodb.GetItemOutput{Item: vehicleLink("vehicle-1")}, nil
		},
		query: func(input *dynamodb.QueryInput) (*dynamodb.QueryOutput, error) {
			if aws.ToInt32(input.Limit) != 20 {
				t.Fatalf("default limit = %d, want 20", aws.ToInt32(input.Limit))
			}
			return &dynamodb.QueryOutput{}, nil
		},
	}
	assertHandlerResponse(t, h, vehicleEventsRequest, http.StatusOK, `{"events":[]}`)
}

func eventFixture(id, eventType, start, end string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{
		"eventId":     &types.AttributeValueMemberN{Value: id},
		"type":        &types.AttributeValueMemberS{Value: eventType},
		"startedAt":   &types.AttributeValueMemberS{Value: start},
		"endedAt":     &types.AttributeValueMemberS{Value: end},
		"overspeedKm": &types.AttributeValueMemberN{Value: "0.7"},
		"vehicleId":   &types.AttributeValueMemberS{Value: "private-vehicle"},
	}
}

func assertVehicleLinkRead(t *testing.T, input *dynamodb.GetItemInput) {
	t.Helper()
	want := map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: "USER#customer-1"},
		"sk": &types.AttributeValueMemberS{Value: "LINK#vehicle-1"},
	}
	if !reflect.DeepEqual(input.Key, want) || !aws.ToBool(input.ConsistentRead) {
		t.Fatalf("unexpected ownership read: %+v", input)
	}
}
