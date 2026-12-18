package query

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

const (
	vehiclesRoute      = "GET /me/vehicles"
	vehicleScoreRoute  = "GET /me/vehicles/{publicId}/score"
	scoreReportsRoute  = "GET /me/vehicles/{publicId}/score-reports"
	vehicleEventsRoute = "GET /me/vehicles/{publicId}/events"
	vehicleEventRoute  = "GET /me/vehicles/{publicId}/events/{eventId}"
	linkRequestRoute   = "GET /me/vehicle-link-requests/{requestId}"
)

// Handler serves the customer query routes.
type Handler struct {
	store vehicleStore
}

func NewHandler(client *dynamodb.Client, tableName string) Handler {
	return Handler{store: vehicleStore{client: client, tableName: tableName}}
}

type vehicleResponse struct {
	PublicID     string `json:"publicId" dynamodbav:"publicId"`
	LinkedAt     string `json:"linkedAt" dynamodbav:"linkedAt"`
	VehicleModel string `json:"vehicleModel,omitempty" dynamodbav:"vehicleModel"`
	PlateNumber  string `json:"plateNumber,omitempty" dynamodbav:"plateNumber"`
}

type scoreResponse struct {
	PublicID    string         `json:"publicId" dynamodbav:"-"`
	ReportID    string         `json:"reportId" dynamodbav:"reportId"`
	ReportDate  string         `json:"reportDate" dynamodbav:"reportDate"`
	Score       *json.Number   `json:"score" dynamodbav:"score"`
	Penalty     *json.Number   `json:"penalty" dynamodbav:"penalty"`
	ScoreChange *json.Number   `json:"scoreChange" dynamodbav:"scoreChange"`
	Today       *drivingTotals `json:"today,omitempty" dynamodbav:"today"`
	Window      *drivingTotals `json:"window,omitempty" dynamodbav:"window"`
}

type drivingTotals struct {
	DistanceKM  json.Number `json:"distanceKm" dynamodbav:"distanceKm"`
	OverspeedKM json.Number `json:"overspeedKm" dynamodbav:"overspeedKm"`
	Accel       int64       `json:"accel" dynamodbav:"accel"`
	Brake       int64       `json:"brake" dynamodbav:"brake"`
	Turn        int64       `json:"turn" dynamodbav:"turn"`
}

func (h Handler) Handle(ctx context.Context, request events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
	authorizer := request.RequestContext.Authorizer
	if authorizer == nil || authorizer.JWT == nil || strings.TrimSpace(authorizer.JWT.Claims["sub"]) == "" {
		return errorResponse(http.StatusUnauthorized, "UNAUTHORIZED"), nil
	}
	sub := authorizer.JWT.Claims["sub"]

	switch request.RouteKey {
	case vehiclesRoute:
		return h.listVehicles(ctx, sub), nil
	case linkRequestRoute:
		return h.vehicleLinkRequest(ctx, sub, request.PathParameters["requestId"]), nil
	case vehicleScoreRoute, scoreReportsRoute, vehicleEventsRoute, vehicleEventRoute:
		publicID := request.PathParameters["publicId"]
		if strings.TrimSpace(publicID) == "" {
			return errorResponse(http.StatusBadRequest, "INVALID_VEHICLE_ID"), nil
		}
		switch request.RouteKey {
		case vehicleScoreRoute:
			return h.latestScore(ctx, sub, publicID), nil
		case scoreReportsRoute:
			return h.listScoreReports(ctx, sub, publicID, request.QueryStringParameters), nil
		case vehicleEventsRoute:
			return h.listEvents(ctx, sub, publicID, request.QueryStringParameters), nil
		case vehicleEventRoute:
			return h.eventDetail(ctx, sub, publicID, request.PathParameters["eventId"]), nil
		}
	}
	return errorResponse(http.StatusNotFound, "ROUTE_NOT_FOUND"), nil
}

func (h Handler) listVehicles(ctx context.Context, sub string) events.APIGatewayV2HTTPResponse {
	items, err := h.store.listVehicles(ctx, sub)
	if err != nil {
		return internalError(ctx, err)
	}

	vehicles := make([]vehicleResponse, 0, len(items))
	for _, item := range items {
		var vehicle vehicleResponse
		if err := attributevalue.UnmarshalMap(item, &vehicle); err != nil {
			return internalError(ctx, err)
		}
		if vehicle.PublicID == "" {
			return internalError(ctx, errors.New("vehicle link has no publicId"))
		}
		vehicles = append(vehicles, vehicle)
	}

	return jsonResponse(http.StatusOK, struct {
		Vehicles []vehicleResponse `json:"vehicles"`
	}{Vehicles: vehicles})
}

func (h Handler) latestScore(ctx context.Context, sub, publicID string) events.APIGatewayV2HTTPResponse {
	item, err := h.store.latestScore(ctx, sub, publicID)
	switch {
	case errors.Is(err, errVehicleNotLinked):
		return errorResponse(http.StatusNotFound, "VEHICLE_NOT_FOUND")
	case errors.Is(err, errScoreNotFound):
		return errorResponse(http.StatusNotFound, "SCORE_NOT_FOUND")
	case err != nil:
		return internalError(ctx, err)
	}

	score := scoreResponse{PublicID: publicID}
	if err := attributevalue.UnmarshalMap(item, &score); err != nil {
		return internalError(ctx, err)
	}
	if score.ReportID == "" || score.ReportDate == "" {
		return internalError(ctx, errors.New("latest score has no reportId or reportDate"))
	}
	return jsonResponse(http.StatusOK, score)
}

func internalError(ctx context.Context, err error) events.APIGatewayV2HTTPResponse {
	slog.ErrorContext(ctx, "query failed", "error", err)
	return errorResponse(http.StatusInternalServerError, "INTERNAL_ERROR")
}

func errorResponse(status int, code string) events.APIGatewayV2HTTPResponse {
	return jsonResponse(status, struct {
		Code string `json:"code"`
	}{Code: code})
}

func jsonResponse(status int, body any) events.APIGatewayV2HTTPResponse {
	data, err := json.Marshal(body)
	if err != nil {
		slog.Error("encode query response", "error", err)
		status = http.StatusInternalServerError
		data = []byte(`{"code":"INTERNAL_ERROR"}`)
	}
	return events.APIGatewayV2HTTPResponse{
		StatusCode: status,
		Headers:    map[string]string{"Content-Type": "application/json"},
		Body:       string(data),
	}
}
