package query

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// The fixture contains DynamoDB attributes emitted by the Sync writer at the recorded commit.
func TestSyncReadModelResponses(t *testing.T) {
	fixture := loadSyncReadModel(t)
	const today = `{"distanceKm":24.1,"overspeedKm":0.7,"accel":2,"brake":0,"turn":0}`
	const window = `{"distanceKm":65.2,"overspeedKm":1.2,"accel":0,"brake":0,"turn":3}`
	const zeroTotals = `{"distanceKm":0,"overspeedKm":0,"accel":0,"brake":0,"turn":0}`
	const kstDay = `{"from":"2026-12-09","to":"2026-12-09"}`
	for _, tt := range []struct {
		name, route, query string
		items              []string
		status             int
		body               string
	}{
		{"vehicles", vehiclesRoute, "{}", []string{"link"}, http.StatusOK,
			`{"vehicles":[{"publicId":"vehicle-1","linkedAt":"2026-12-08T15:00:00.004Z"}]}`},
		{"latest score preserves precision and zero penalty", vehicleScoreRoute, "{}", []string{"link", "latest"}, http.StatusOK,
			`{"publicId":"vehicle-1","reportId":"9007199254740993","reportDate":"2026-12-09","score":91.253,"penalty":0,"scoreChange":-1.75,"today":` + today + `,"window":` + window + `}`},
		{"latest report with no calculated score", vehicleScoreRoute, "{}", []string{"link", "unscoredLatest"}, http.StatusOK,
			`{"publicId":"vehicle-1","reportId":"9007199254740995","reportDate":"2026-12-09","score":null,"penalty":null,"scoreChange":null,"today":` + zeroTotals + `,"window":` + zeroTotals + `}`},
		{"no latest report", vehicleScoreRoute, "{}", []string{"link"}, http.StatusNotFound, `{"code":"SCORE_NOT_FOUND"}`},
		{"score history", scoreReportsRoute, kstDay, []string{"link", "latest", "report", "event"}, http.StatusOK,
			`{"reports":[{"reportId":"9007199254740993","reportDate":"2026-12-09","score":91.253,"today":` + today + `,"window":` + window + `}]}`},
		{"event list at KST day boundary", vehicleEventsRoute, kstDay, []string{"link", "latest", "report", "event"}, http.StatusOK,
			`{"events":[{"eventId":"9007199254740994","publicId":"vehicle-1","type":"OVERSPEED","startedAt":"2026-12-08T15:00:00.004Z","endedAt":"2026-12-08T15:00:01.004Z","overspeedKm":0.7}]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			items := make([]map[string]types.AttributeValue, 0, len(tt.items))
			for _, name := range tt.items {
				item, ok := fixture[name]
				if !ok {
					t.Fatalf("fixture is missing %q", name)
				}
				items = append(items, item)
			}
			h := Handler{store: vehicleStore{client: syncFixtureReader(items)}}
			event := fmt.Sprintf(`{"version":"2.0","routeKey":%q,%s,"pathParameters":{"publicId":"vehicle-1"},"queryStringParameters":%s}`,
				tt.route, jwtContext, tt.query)
			assertHandlerResponse(t, h, event, tt.status, tt.body)
		})
	}
}

func loadSyncReadModel(t *testing.T) map[string]map[string]types.AttributeValue {
	t.Helper()
	raw, err := os.ReadFile("testdata/sync_read_model.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		SyncCommit string                     `json:"syncCommit"`
		Items      map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	t.Logf("Sync fixture source commit: %s", fixture.SyncCommit)
	items := make(map[string]map[string]types.AttributeValue, len(fixture.Items))
	for name, raw := range fixture.Items {
		item, err := attributevalue.UnmarshalMapJSON(raw)
		if err != nil {
			t.Fatalf("decode Sync item %q: %v", name, err)
		}
		items[name] = item
	}
	return items
}

func syncFixtureReader(items []map[string]types.AttributeValue) stubDynamoReader {
	return stubDynamoReader{
		getItem: func(input *dynamodb.GetItemInput) (*dynamodb.GetItemOutput, error) {
			for _, item := range items {
				if syncString(item, "pk") == syncString(input.Key, "pk") &&
					syncString(item, "sk") == syncString(input.Key, "sk") {
					return &dynamodb.GetItemOutput{Item: item}, nil
				}
			}
			return &dynamodb.GetItemOutput{}, nil
		},
		query: func(input *dynamodb.QueryInput) (*dynamodb.QueryOutput, error) {
			params := input.ExpressionAttributeValues
			result := &dynamodb.QueryOutput{}
			for _, item := range items {
				pk, sk := syncString(item, "pk"), syncString(item, "sk")
				if user := syncString(params, ":user"); user != "" {
					if pk == user && strings.HasPrefix(sk, syncString(params, ":link")) {
						result.Items = append(result.Items, item)
					}
				} else if pk == syncString(params, ":vehicle") &&
					sk >= syncString(params, ":start") && sk <= syncString(params, ":end") {
					result.Items = append(result.Items, item)
				}
			}
			return result, nil
		},
	}
}

func syncString(item map[string]types.AttributeValue, name string) string {
	if value, ok := item[name].(*types.AttributeValueMemberS); ok {
		return value.Value
	}
	return ""
}
