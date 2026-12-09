package main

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
	// Read ownership from the base table before looking up any vehicle data.
	link, err := s.getItem(ctx, "USER#"+sub, "LINK#"+publicID, true)
	if err != nil {
		return nil, fmt.Errorf("check vehicle ownership: %w", err)
	}
	if len(link) == 0 {
		return nil, errVehicleNotLinked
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
