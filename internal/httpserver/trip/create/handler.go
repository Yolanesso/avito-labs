package create

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	api "github.com/Yolanesso/avito-labs/internal/generated"
	"github.com/Yolanesso/avito-labs/internal/httpserver/response"
	"github.com/Yolanesso/avito-labs/internal/model"
	"github.com/Yolanesso/avito-labs/internal/service"
)

type Handler struct {
	service tripCreator
}

func New(service tripCreator) *Handler {
	return &Handler{service: service}
}

func (h *Handler) Handle(w http.ResponseWriter, r *http.Request) {
	var request api.CreateTripJSONRequestBody
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&request); err != nil {
		response.InvalidRequest(w, r, fmt.Sprintf("Invalid JSON body: %v", err))
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		response.InvalidRequest(w, r, "Request body must contain one JSON object")
		return
	}

	input := service.CreateTripInput{
		UserID:   request.UserId,
		DriverID: request.DriverId,
		StartPoint: model.Coordinates{
			Latitude:  request.StartPoint.Latitude,
			Longitude: request.StartPoint.Longitude,
		},
		EndPoint: model.Coordinates{
			Latitude:  request.EndPoint.Latitude,
			Longitude: request.EndPoint.Longitude,
		},
		Price: request.Price,
	}
	if err := input.Validate(); err != nil {
		response.InvalidRequest(w, r, err.Error())
		return
	}

	value, err := h.service.Create(r.Context(), input)
	if err != nil {
		response.DomainError(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/trips/"+value.ID.String())
	response.JSON(w, http.StatusCreated, response.TripToAPI(value))
}
