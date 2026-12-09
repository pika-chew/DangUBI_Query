package query

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

var (
	errVehicleNotLinked = errors.New("vehicle is not linked to this customer")
	errScoreNotFound    = errors.New("vehicle has no latest score report")
	errEventNotFound    = errors.New("vehicle event was not found")
	errRequestNotFound  = errors.New("vehicle link request was not found")
)

type dynamoReader interface {
	dynamodb.QueryAPIClient
	GetItem(context.Context, *dynamodb.GetItemInput, ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
}

type vehicleStore struct {
	client    dynamoReader
	tableName string
}

func (s vehicleStore) listVehicles(ctx context.Context, sub string) ([]map[string]types.AttributeValue, error) {
	pages := dynamodb.NewQueryPaginator(s.client, &dynamodb.QueryInput{
		TableName:              aws.String(s.tableName),
		KeyConditionExpression: aws.String("#pk = :user AND begins_with(#sk, :link)"),
		ExpressionAttributeNames: map[string]string{
			"#pk": "pk",
			"#sk": "sk",
		},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":user": &types.AttributeValueMemberS{Value: "USER#" + sub},
			":link": &types.AttributeValueMemberS{Value: "LINK#"},
		},
	})

	var links []map[string]types.AttributeValue
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("list vehicle links: %w", err)
		}
		links = append(links, page.Items...)
	}
	return links, nil
}

func (s vehicleStore) latestScore(ctx context.Context, sub, publicID string) (map[string]types.AttributeValue, error) {
	if err := s.requireVehicleLink(ctx, sub, publicID); err != nil {
		return nil, err
	}

	report, err := s.getItem(ctx, "VEHICLE#"+publicID, "SCORE#LATEST", false)
	if err != nil {
		return nil, fmt.Errorf("read latest vehicle score: %w", err)
	}
	if len(report) == 0 {
		return nil, errScoreNotFound
	}
	return report, nil
}

func (s vehicleStore) history(ctx context.Context, sub, publicID string, page historyPage, keys historyKeys) ([]map[string]types.AttributeValue, string, error) {
	if err := s.requireVehicleLink(ctx, sub, publicID); err != nil {
		return nil, "", err
	}

	pk := &types.AttributeValueMemberS{Value: "VEHICLE#" + publicID}
	input := &dynamodb.QueryInput{
		TableName:              aws.String(s.tableName),
		ScanIndexForward:       aws.Bool(false),
		Limit:                  aws.Int32(page.limit),
		KeyConditionExpression: aws.String("#pk = :vehicle AND #sk BETWEEN :start AND :end"),
		ExpressionAttributeNames: map[string]string{
			"#pk": "pk",
			"#sk": "sk",
		},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":vehicle": pk,
			":start":   &types.AttributeValueMemberS{Value: keys.first},
			":end":     &types.AttributeValueMemberS{Value: keys.last},
		},
	}
	if page.after != "" {
		input.ExclusiveStartKey = map[string]types.AttributeValue{
			"pk": pk,
			"sk": &types.AttributeValueMemberS{Value: page.after},
		}
	}

	result, err := s.client.Query(ctx, input)
	if err != nil {
		return nil, "", fmt.Errorf("query vehicle history: %w", err)
	}
	if len(result.LastEvaluatedKey) == 0 {
		return result.Items, "", nil
	}
	key, ok := result.LastEvaluatedKey["sk"].(*types.AttributeValueMemberS)
	if !ok || !keys.contains(key.Value) {
		return nil, "", errors.New("vehicle history query returned an invalid continuation key")
	}
	return result.Items, key.Value, nil
}

func (s vehicleStore) eventByID(ctx context.Context, sub, publicID string, eventID int64) (map[string]types.AttributeValue, error) {
	if err := s.requireVehicleLink(ctx, sub, publicID); err != nil {
		return nil, err
	}

	// Sync writes this detail item alongside the time-ordered event item.
	item, err := s.getItem(ctx, "VEHICLE#"+publicID, fmt.Sprintf("EVENT_ID#%020d", eventID), false)
	if err != nil {
		return nil, fmt.Errorf("read vehicle event: %w", err)
	}
	if len(item) == 0 {
		return nil, errEventNotFound
	}
	return item, nil
}

func (s vehicleStore) linkRequest(ctx context.Context, sub, requestID string) (map[string]types.AttributeValue, error) {
	// Poll the caller's partition so recent status changes are visible as soon as they are written.
	item, err := s.getItem(ctx, "USER#"+sub, "REQUEST#"+requestID, true)
	if err != nil {
		return nil, fmt.Errorf("read vehicle link request: %w", err)
	}
	if len(item) == 0 {
		return nil, errRequestNotFound
	}
	return item, nil
}

func (s vehicleStore) requireVehicleLink(ctx context.Context, sub, publicID string) error {
	// Read ownership from the base table before looking up any vehicle data.
	link, err := s.getItem(ctx, "USER#"+sub, "LINK#"+publicID, true)
	if err != nil {
		return fmt.Errorf("check vehicle ownership: %w", err)
	}
	if len(link) == 0 {
		return errVehicleNotLinked
	}
	return nil
}

func (s vehicleStore) getItem(ctx context.Context, pk, sk string, consistent bool) (map[string]types.AttributeValue, error) {
	result, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(s.tableName),
		ConsistentRead: aws.Bool(consistent),
		Key: map[string]types.AttributeValue{
			"pk": &types.AttributeValueMemberS{Value: pk},
			"sk": &types.AttributeValueMemberS{Value: sk},
		},
	})
	if err != nil {
		return nil, err
	}
	return result.Item, nil
}
