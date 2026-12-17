package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/recordapp/recordapp-api/internal/domain"
	"github.com/recordapp/recordapp-api/internal/service"
)

func (a *API) previewPlan(w http.ResponseWriter, r *http.Request) {
	var in service.PreviewInput
	if err := decodeJSON(w, r, &in); err != nil {
		a.handleError(w, r, err)
		return
	}
	preview, err := a.Service.PreviewPlan(r.Context(), in)
	if err != nil {
		a.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (a *API) listPlans(w http.ResponseWriter, r *http.Request) {
	plans, err := a.Service.ListPlans(r.Context(), currentUser(r).ID, r.URL.Query().Get("category_id"))
	if err != nil {
		a.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, plans)
}

func (a *API) createPlan(w http.ResponseWriter, r *http.Request) {
	var in domain.PlanInput
	if err := decodeJSON(w, r, &in); err != nil {
		a.handleError(w, r, err)
		return
	}
	plan, err := a.Service.CreatePlan(r.Context(), currentUser(r).ID, in)
	if err != nil {
		a.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, plan)
}

func (a *API) getPlan(w http.ResponseWriter, r *http.Request) {
	plan, err := a.Service.GetPlanDetail(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"))
	if err != nil {
		a.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

func (a *API) updatePlan(w http.ResponseWriter, r *http.Request) {
	var in domain.PlanInput
	if err := decodeJSON(w, r, &in); err != nil {
		a.handleError(w, r, err)
		return
	}
	plan, err := a.Service.UpdatePlan(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"), in)
	if err != nil {
		a.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

func (a *API) deletePlan(w http.ResponseWriter, r *http.Request) {
	if err := a.Service.DeletePlan(r.Context(), currentUser(r).ID, chi.URLParam(r, "id")); err != nil {
		a.handleError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
