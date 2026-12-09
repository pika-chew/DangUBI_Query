package query

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const eventKeyTimeLayout = "2006-01-02T15:04:05.000Z"

var kst = time.FixedZone("KST", 9*60*60)

type vehicleEvent struct {
	EventID     string       `json:"eventId" dynamodbav:"eventId"`
	PublicID    string       `json:"publicId" dynamodbav:"-"`
	Type        string       `json:"type" dynamodbav:"type"`
	StartedAt   string       `json:"startedAt" dynamodbav:"startedAt"`
	EndedAt     string       `json:"endedAt" dynamodbav:"endedAt"`
	OverspeedKM *json.Number `json:"overspeedKm,omitempty" dynamodbav:"overspeedKm"`
}

func (h Handler) listEvents(ctx context.Context, sub, publicID string, query map[string]string) events.APIGatewayV2HTTPResponse {
	page, keys, code := parseHistoryPage(publicID, query, eventHistoryKeys)
	if code != "" {
		return errorResponse(http.StatusBadRequest, code)
	}

	items, nextKey, err := h.store.history(ctx, sub, publicID, page, keys)
	switch {
	case errors.Is(err, errVehicleNotLinked):
		return errorResponse(http.StatusNotFound, "VEHICLE_NOT_FOUND")
	case err != nil:
		return internalError(ctx, err)
	}

	result := make([]vehicleEvent, 0, len(items))
	for _, item := range items {
		event, err := decodeVehicleEvent(publicID, item)
		if err != nil {
			return internalError(ctx, err)
		}
		result = append(result, event)
	}

	nextToken, err := page.nextToken(publicID, nextKey)
	if err != nil {
		return internalError(ctx, err)
	}
	return jsonResponse(http.StatusOK, struct {
		Events    []vehicleEvent `json:"events"`
		NextToken string         `json:"nextToken,omitempty"`
	}{Events: result, NextToken: nextToken})
}

func (h Handler) eventDetail(ctx context.Context, sub, publicID, rawID string) events.APIGatewayV2HTTPResponse {
	eventID, ok := parseEventID(rawID)
	if !ok {
		return errorResponse(http.StatusBadRequest, "INVALID_EVENT_ID")
	}

	item, err := h.store.eventByID(ctx, sub, publicID, eventID)
	switch {
	case errors.Is(err, errVehicleNotLinked):
		return errorResponse(http.StatusNotFound, "VEHICLE_NOT_FOUND")
	case errors.Is(err, errEventNotFound):
		return errorResponse(http.StatusNotFound, "EVENT_NOT_FOUND")
	case err != nil:
		return internalError(ctx, err)
	}

	event, err := decodeVehicleEvent(publicID, item)
	if err != nil {
		return internalError(ctx, err)
	}
	if event.EventID != rawID {
		return internalError(ctx, errors.New("event ID does not match its detail key"))
	}
	return jsonResponse(http.StatusOK, event)
}

func decodeVehicleEvent(publicID string, item map[string]types.AttributeValue) (vehicleEvent, error) {
	event := vehicleEvent{PublicID: publicID}
	if err := attributevalue.UnmarshalMap(item, &event); err != nil {
		return vehicleEvent{}, err
	}
	if _, ok := parseEventID(event.EventID); !ok {
		return vehicleEvent{}, errors.New("vehicle event has an invalid eventId")
	}
	start, startErr := time.Parse(time.RFC3339Nano, event.StartedAt)
	end, endErr := time.Parse(time.RFC3339Nano, event.EndedAt)
	if startErr != nil || endErr != nil || end.Before(start) {
		return vehicleEvent{}, errors.New("vehicle event has invalid timestamps")
	}
	switch event.Type {
	case "ACCEL", "BRAKE", "TURN":
		event.OverspeedKM = nil
	case "OVERSPEED":
	default:
		return vehicleEvent{}, errors.New("vehicle event has an invalid type")
	}
	return event, nil
}

func parseEventID(value string) (int64, bool) {
	id, err := strconv.ParseInt(value, 10, 64)
	return id, err == nil && id > 0 && strconv.FormatInt(id, 10) == value
}

func eventHistoryKeys(page historyPage) historyKeys {
	const prefix = "EVENT#"
	// Filter by KST calendar days while keeping sort keys in fixed-width UTC.
	start, _ := time.ParseInLocation(historyDateLayout, page.from, kst)
	end, _ := time.ParseInLocation(historyDateLayout, page.to, kst)
	end = end.AddDate(0, 0, 1).Add(-time.Millisecond)
	return historyKeys{
		first: prefix + start.UTC().Format(eventKeyTimeLayout) + "#",
		last:  prefix + end.UTC().Format(eventKeyTimeLayout) + "#" + maxHistoryIDKey,
		valid: func(key string) bool {
			event, ok := strings.CutPrefix(key, prefix)
			stamp, id, hasID := strings.Cut(event, "#")
			instant, err := time.Parse(eventKeyTimeLayout, stamp)
			return ok && hasID && err == nil && instant.Format(eventKeyTimeLayout) == stamp && validHistoryKeyID(id)
		},
	}
}
