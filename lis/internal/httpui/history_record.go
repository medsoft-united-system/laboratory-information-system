package httpui

import (
	"context"
	"errors"
	"net/http"
	"time"

	"laboratory-information-system/lis/internal/analyses"
	"laboratory-information-system/lis/internal/domain"
)

type historyRow struct{ ID, Patient, Test, Value, Issued, Saved, URL, Connection, Origin, EndpointID, OrderID, ResultID string }

func (h handler) historyRecord(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !domain.ValidID(id) {
		http.Error(w, "Некорректный ID истории", 400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	record, err := h.archive.Get(ctx, id)
	if err != nil {
		status := http.StatusServiceUnavailable
		if errors.Is(err, analyses.ErrNotFound) {
			status = http.StatusNotFound
		}
		h.renderStatus(w, page{Title: "История", Message: "Локальная запись истории недоступна"}, status)
		return
	}
	d := record.Details
	view := &orderView{Connection: record.ConnectionName, ID: d.Order.ID, Patient: d.Patient.Name, PatientID: d.Patient.ID, BirthDate: birthDate(d.Patient.BirthDate), Gender: gender(d.Patient.Gender), Practitioner: d.Practitioner.Name, PractitionerID: d.Practitioner.ID, HistoricalDoctor: !d.Practitioner.Active, Test: d.Order.Name, LOINC: d.Order.LOINC, Comment: d.Order.Comment, Authored: displayTime(d.Order.AuthoredAt), Status: "Выполнен · локальная история", Completed: true, Value: d.Result.Value, Issued: displayTime(d.Result.IssuedAt), ResultID: d.Result.ID, BackURL: "/history"}
	h.render(w, page{Title: "Локальная история анализа", Message: "Результат сохранён в LIS", Detail: "Сохранено: " + displayTime(record.SavedAt) + ".", Order: view})
}
