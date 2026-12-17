package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/recordapp/recordapp-api/internal/domain"
)

func (a *API) listCategories(w http.ResponseWriter, r *http.Request) {
	categories, err := a.Service.ListCategories(r.Context(), currentUser(r).ID)
	if err != nil {
		a.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, categories)
}

func (a *API) createCategory(w http.ResponseWriter, r *http.Request) {
	var in domain.CategoryInput
	if err := decodeJSON(w, r, &in); err != nil {
		a.handleError(w, r, err)
		return
	}
	category, err := a.Service.CreateCategory(r.Context(), currentUser(r).ID, in)
	if err != nil {
		a.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, category)
}

func (a *API) updateCategory(w http.ResponseWriter, r *http.Request) {
	var in domain.CategoryInput
	if err := decodeJSON(w, r, &in); err != nil {
		a.handleError(w, r, err)
		return
	}
	category, err := a.Service.UpdateCategory(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"), in)
	if err != nil {
		a.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, category)
}

func (a *API) deleteCategory(w http.ResponseWriter, r *http.Request) {
	if err := a.Service.DeleteCategory(r.Context(), currentUser(r).ID, chi.URLParam(r, "id")); err != nil {
		a.handleError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
