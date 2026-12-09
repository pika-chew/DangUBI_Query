package main

import (
	"context"
	"log"
	"os"
	"strings"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

func main() {
	tableName := strings.TrimSpace(os.Getenv("CUSTOMER_SCORE_TABLE_NAME"))
	if tableName == "" {
		log.Fatal("CUSTOMER_SCORE_TABLE_NAME is required")
	}

	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Fatalf("load AWS SDK configuration: %v", err)
	}

	query := handler{store: vehicleStore{client: dynamodb.NewFromConfig(cfg), tableName: tableName}}
	lambda.Start(query.handle)
}
