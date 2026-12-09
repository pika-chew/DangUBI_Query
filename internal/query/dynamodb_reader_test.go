package query

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func TestListVehicles(t *testing.T) {
	firstLink := vehicleLink("vehicle-1")
	secondLink := vehicleLink("vehicle-2")
	cursor := map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: "USER#customer-1"},
		"sk": &types.AttributeValueMemberS{Value: "LINK#vehicle-1"},
	}
	var cursors []map[string]types.AttributeValue
	store := vehicleStore{
		tableName: "customer-read-model",
		client: stubDynamoReader{
			query: func(input *dynamodb.QueryInput) (*dynamodb.QueryOutput, error) {
				if aws.ToString(input.TableName) != "customer-read-model" ||
					aws.ToString(input.KeyConditionExpression) != "#pk = :user AND begins_with(#sk, :link)" ||
					!reflect.DeepEqual(input.ExpressionAttributeNames, map[string]string{"#pk": "pk", "#sk": "sk"}) ||
					!reflect.DeepEqual(input.ExpressionAttributeValues, map[string]types.AttributeValue{
						":user": &types.AttributeValueMemberS{Value: "USER#customer-1"},
						":link": &types.AttributeValueMemberS{Value: "LINK#"},
					}) {
					t.Fatalf("unexpected vehicle link query: %+v", input)
				}
				cursors = append(cursors, input.ExclusiveStartKey)
				switch len(cursors) {
				case 1:
					return &dynamodb.QueryOutput{
						Items:            []map[string]types.AttributeValue{firstLink},
						LastEvaluatedKey: cursor,
					}, nil
				case 2:
					return &dynamodb.QueryOutput{Items: []map[string]types.AttributeValue{secondLink}}, nil
				default:
					t.Fatalf("unexpected Query call %d", len(cursors))
					return nil, nil
				}
			},
		},
	}

	got, err := store.listVehicles(t.Context(), "customer-1")
	if err != nil {
		t.Fatal(err)
	}
	if want := []map[string]types.AttributeValue{firstLink, secondLink}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got links %v, want %v", got, want)
	}
	if want := []map[string]types.AttributeValue{nil, cursor}; !reflect.DeepEqual(cursors, want) {
		t.Fatalf("got cursors %v, want %v", cursors, want)
	}
}

func TestListVehiclesReturnsQueryError(t *testing.T) {
	readErr := errors.New("DynamoDB unavailable")
	store := vehicleStore{
		client: stubDynamoReader{
			query: func(*dynamodb.QueryInput) (*dynamodb.QueryOutput, error) {
				return nil, readErr
			},
		},
	}

	links, err := store.listVehicles(t.Context(), "customer-1")
	if links != nil || !errors.Is(err, readErr) {
		t.Fatalf("got links %v and error %v, want no links and %v", links, err, readErr)
	}
}

func TestLatestScore(t *testing.T) {
	link := vehicleLink("vehicle-1")
	report := map[string]types.AttributeValue{
		"reportId": &types.AttributeValueMemberN{Value: "42"},
		"score":    &types.AttributeValueMemberN{Value: "91.5"},
	}
	unscoredReport := map[string]types.AttributeValue{
		"reportId": &types.AttributeValueMemberN{Value: "42"},
		"score":    &types.AttributeValueMemberNULL{Value: true},
	}
	readErr := errors.New("DynamoDB unavailable")
	tests := []struct {
		name     string
		link     map[string]types.AttributeValue
		linkErr  error
		report   map[string]types.AttributeValue
		scoreErr error
		wantErr  error
		calls    int
	}{
		{name: "linked vehicle", link: link, report: report, calls: 2},
		{name: "report has null score", link: link, report: unscoredReport, calls: 2},
		{name: "vehicle outside customer links", wantErr: errVehicleNotLinked, calls: 1},
		{name: "report is absent", link: link, wantErr: errScoreNotFound, calls: 2},
		{name: "ownership lookup fails", linkErr: readErr, wantErr: readErr, calls: 1},
		{name: "report lookup fails", link: link, scoreErr: readErr, wantErr: readErr, calls: 2},
	}
	expectedKeys := []map[string]types.AttributeValue{
		{
			"pk": &types.AttributeValueMemberS{Value: "USER#customer-1"},
			"sk": &types.AttributeValueMemberS{Value: "LINK#vehicle-1"},
		},
		{
			"pk": &types.AttributeValueMemberS{Value: "VEHICLE#vehicle-1"},
			"sk": &types.AttributeValueMemberS{Value: "SCORE#LATEST"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			store := vehicleStore{
				tableName: "customer-read-model",
				client: stubDynamoReader{
					getItem: func(input *dynamodb.GetItemInput) (*dynamodb.GetItemOutput, error) {
						if calls >= tt.calls {
							t.Fatalf("unexpected GetItem call %d", calls+1)
						}
						if aws.ToString(input.TableName) != "customer-read-model" ||
							!reflect.DeepEqual(input.Key, expectedKeys[calls]) ||
							aws.ToBool(input.ConsistentRead) != (calls == 0) {
							t.Fatalf("unexpected GetItem input for call %d: %+v", calls+1, input)
						}
						calls++
						if calls == 1 {
							return &dynamodb.GetItemOutput{Item: tt.link}, tt.linkErr
						}
						return &dynamodb.GetItemOutput{Item: tt.report}, tt.scoreErr
					},
				},
			}

			got, err := store.latestScore(t.Context(), "customer-1", "vehicle-1")
			if !errors.Is(err, tt.wantErr) || !reflect.DeepEqual(got, tt.report) {
				t.Fatalf("got report %v and error %v, want report %v and error %v", got, err, tt.report, tt.wantErr)
			}
			if calls != tt.calls {
				t.Fatalf("got %d GetItem calls, want %d", calls, tt.calls)
			}
		})
	}
}

func vehicleLink(publicID string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"publicId": &types.AttributeValueMemberS{Value: publicID}}
}

type stubDynamoReader struct {
	query   func(*dynamodb.QueryInput) (*dynamodb.QueryOutput, error)
	getItem func(*dynamodb.GetItemInput) (*dynamodb.GetItemOutput, error)
}

func (s stubDynamoReader) Query(_ context.Context, input *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	return s.query(input)
}

func (s stubDynamoReader) GetItem(_ context.Context, input *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	return s.getItem(input)
}
