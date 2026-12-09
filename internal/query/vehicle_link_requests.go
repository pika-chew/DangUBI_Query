package query

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
)

const maxLinkRequestIDBytes = 128

type linkRequestResponse struct {
	RequestID     string `json:"requestId" dynamodbav:"-"`
	Status        string `json:"status" dynamodbav:"status"`
	PublicID      string `json:"publicId,omitempty" dynamodbav:"publicId"`
	FailureReason string `json:"failureReason,omitempty" dynamodbav:"failureReason"`
	UpdatedAt     string `json:"updatedAt,omitempty" dynamodbav:"updatedAt"`
}

func (h Handler) vehicleLinkRequest(ctx context.Context, sub, requestID string) events.APIGatewayV2HTTPResponse {
	if strings.TrimSpace(requestID) == "" || len(requestID) > maxLinkRequestIDBytes {
		return errorResponse(http.StatusBadRequest, "INVALID_REQUEST_ID")
	}
	item, err := h.store.linkRequest(ctx, sub, requestID)
	switch {
	case errors.Is(err, errRequestNotFound):
		return errorResponse(http.StatusNotFound, "REQUEST_NOT_FOUND")
	case err != nil:
		return internalError(ctx, err)
	}

	result := linkRequestResponse{RequestID: requestID}
	if err := attributevalue.UnmarshalMap(item, &result); err != nil {
		return internalError(ctx, err)
	}
	switch result.Status {
	case "PENDING":
		result.PublicID = ""
		result.FailureReason = ""
	case "PROCESSED":
		if strings.TrimSpace(result.PublicID) == "" {
			return internalError(ctx, errors.New("processed link request has no publicId"))
		}
		result.FailureReason = ""
	case "LINK_FAILED":
		if result.FailureReason != "NO_AVAILABLE_VEHICLE" && result.FailureReason != "VEHICLE_LIMIT_EXCEEDED" {
			return internalError(ctx, errors.New("failed link request has an invalid failureReason"))
		}
		result.PublicID = ""
	default:
		return internalError(ctx, errors.New("link request has an invalid status"))
	}
	return jsonResponse(http.StatusOK, result)
}
