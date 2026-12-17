package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/recordapp/recordapp-api/internal/service"
)

func (a *API) listOccurrences(w http.ResponseWriter, r *http.Request) {
	query := service.OccurrenceQuery{
		Status:     r.URL.Query().Get("status"),
		PlanID:     r.URL.Query().Get("plan_id"),
		CategoryID: r.URL.Query().Get("category_id"),
	}
	occurrences, err := a.Service.ListOccurrences(r.Context(), currentUser(r).ID, query)
	if err != nil {
		a.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"occurrences": occurrences})
}

func (a *API) completeOccurrence(w http.ResponseWriter, r *http.Request) {
	occurrence, err := a.Service.CompleteOccurrence(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"), "web")
	if err != nil {
		a.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, occurrence)
}

func (a *API) skipOccurrence(w http.ResponseWriter, r *http.Request) {
	occurrence, err := a.Service.SkipOccurrence(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"))
	if err != nil {
		a.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, occurrence)
}
