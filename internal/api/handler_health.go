package api

import (
	"net/http"
)

type healthResponse struct {
	Status string `json:"status"`
}

func HandlerHealth(w http.ResponseWriter, r *http.Request) {
	RespondOK(w, healthResponse{Status: "ok"})
}
