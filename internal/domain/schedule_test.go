package domain

import (
	"errors"
	"testing"
	"time"
)

func basePlanInput() PlanInput {
	return PlanInput{
		CategoryID:           "cat",
		Title:                "Tomar pastilla",
		Description:          "Con comida",
		StartDate:            "2026-12-17",
		DurationDays:         5,
		Times:                []string{"21:00", "09:00"},
		Timezone:             "America/Caracas",
		NudgeIntervalMinutes: 30,
		MaxNudges:            3,
	}
}

func TestGenerateOccurrencesExample(t *testing.T) {
	now := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	in, err := ValidateAndNormalizeSchedule(basePlanInput())
	if err != nil {
		t.Fatalf("validación inesperada: %v", err)
	}
	if got, want := in.Times, []string{"09:00", "21:00"}; got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("horarios no normalizados: %v", got)
	}

	all, future, err := GenerateOccurrences(in, now)
	if err != nil {
		t.Fatalf("generación inesperada: %v", err)
	}
	if len(all) != 10 || len(future) != 10 {
		t.Fatalf("se esperaban 10 actividades, all=%d future=%d", len(all), len(future))
	}
	// 09:00 en Caracas (UTC-4) son las 13:00 UTC.
	if got := all[0].ScheduledAt.Format(time.RFC3339); got != "2026-12-17T13:00:00Z" {
		t.Fatalf("primera actividad inesperada: %s", got)
	}
	if got := all[0].LocalDate + " " + all[0].LocalTime; got != "2026-12-17 09:00" {
		t.Fatalf("horario local inesperado: %s", got)
	}
	last := all[len(all)-1]
	if got := last.ScheduledAt.Format(time.RFC3339); got != "2026-12-22T01:00:00Z" {
		t.Fatalf("última actividad inesperada: %s", got)
	}
	if last.LocalDate != "2026-12-21" || last.LocalTime != "21:00" {
		t.Fatalf("última actividad local inesperada: %+v", last)
	}
}

func TestGenerateOccurrencesSkipsPastSlots(t *testing.T) {
	// 10:00 en Caracas: la actividad de las 09:00 de hoy ya pasó.
	now := time.Date(2026, 12, 17, 14, 0, 0, 0, time.UTC)
	in, err := ValidateAndNormalizeSchedule(basePlanInput())
	if err != nil {
		t.Fatal(err)
	}
	all, future, err := GenerateOccurrences(in, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 10 || len(future) != 9 {
		t.Fatalf("all=%d future=%d, se esperaban 10 y 9", len(all), len(future))
	}
	if future[0].LocalDate != "2026-12-17" || future[0].LocalTime != "21:00" {
		t.Fatalf("primera futura inesperada: %+v", future[0])
	}
}

func TestStartDateIsPast(t *testing.T) {
	// 02:00 UTC del 17 dic son las 22:00 del 16 dic en Caracas.
	lateInCaracas := time.Date(2026, 12, 17, 2, 0, 0, 0, time.UTC)
	if StartDateIsPast("2026-12-16", "America/Caracas", lateInCaracas) {
		t.Fatal("16 dic todavía es hoy a las 22:00 en Caracas")
	}
	if !StartDateIsPast("2026-12-15", "America/Caracas", lateInCaracas) {
		t.Fatal("15 dic ya pasó en Caracas")
	}
	// 06:00 UTC del 17 dic son las 02:00 del 17 dic en Caracas.
	earlyInCaracas := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	if !StartDateIsPast("2026-12-16", "America/Caracas", earlyInCaracas) {
		t.Fatal("16 dic ya pasó en Caracas")
	}
	if StartDateIsPast("2026-12-17", "America/Caracas", earlyInCaracas) {
		t.Fatal("17 dic es hoy en Caracas")
	}
}

func TestIsQuietHours(t *testing.T) {
	crossingMidnight := "America/Caracas" // UTC-4
	local2200 := time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC)
	local2230 := time.Date(2026, 12, 18, 2, 30, 0, 0, time.UTC)
	local0600 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	local1200 := time.Date(2026, 12, 17, 16, 0, 0, 0, time.UTC)

	if !IsQuietHours(local2200, crossingMidnight, "22:00", "07:00") {
		t.Fatal("22:00 debe estar dentro de 22:00–07:00")
	}
	if !IsQuietHours(local2230, crossingMidnight, "22:00", "07:00") {
		t.Fatal("22:30 debe estar dentro de 22:00–07:00")
	}
	if !IsQuietHours(local0600, crossingMidnight, "22:00", "07:00") {
		t.Fatal("06:00 debe estar dentro de 22:00–07:00")
	}
	if IsQuietHours(local1200, crossingMidnight, "22:00", "07:00") {
		t.Fatal("12:00 no debe estar en horas de silencio")
	}
	if IsQuietHours(local1200, crossingMidnight, "13:00", "15:00") {
		t.Fatal("12:00 no debe estar en 13:00–15:00")
	}
	if !IsQuietHours(time.Date(2026, 12, 17, 18, 0, 0, 0, time.UTC), crossingMidnight, "13:00", "15:00") {
		t.Fatal("14:00 local debe estar en 13:00–15:00")
	}
	if IsQuietHours(local1200, crossingMidnight, "07:00", "07:00") {
		t.Fatal("inicio igual a fin desactiva las horas de silencio")
	}
}

func TestValidatePlanInput(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*PlanInput)
	}{
		{"sin título", func(p *PlanInput) { p.Title = "  " }},
		{"duración cero", func(p *PlanInput) { p.DurationDays = 0 }},
		{"duración excesiva", func(p *PlanInput) { p.DurationDays = MaxDurationDays + 1 }},
		{"zona inválida", func(p *PlanInput) { p.Timezone = "Marte/Olimpo" }},
		{"hora inválida", func(p *PlanInput) { p.Times = []string{"25:00"} }},
		{"sin horas", func(p *PlanInput) { p.Times = nil }},
		{"fecha inválida", func(p *PlanInput) { p.StartDate = "17-12-2026" }},
		{"reavisos negativos", func(p *PlanInput) { p.MaxNudges = -1 }},
		{"intervalo pequeño", func(p *PlanInput) { p.NudgeIntervalMinutes = 1 }},
		{"demasiadas actividades", func(p *PlanInput) {
			p.DurationDays = 200
			p.Times = []string{"01:00", "02:00", "03:00", "04:00", "05:00", "06:00"}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := basePlanInput()
			tc.mutate(&in)
			_, err := ValidateAndNormalizeSchedule(in)
			var validation *ValidationError
			if !errors.As(err, &validation) {
				t.Fatalf("se esperaba ValidationError, got %v", err)
			}
		})
	}

	in := basePlanInput()
	in.Times = []string{"09:00", "09:00", "21:00"}
	out, err := ValidateAndNormalizeSchedule(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Times) != 2 {
		t.Fatalf("se esperaban 2 horarios únicos, got %v", out.Times)
	}
}

func TestValidateCategoryInput(t *testing.T) {
	name, color, icon, err := ValidateCategoryInput("  Salud  ", "#DC2626", "Heart")
	if err != nil {
		t.Fatal(err)
	}
	if name != "Salud" || color != "#dc2626" || icon != "heart" {
		t.Fatalf("normalización inesperada: %q %q %q", name, color, icon)
	}
	if _, _, _, err := ValidateCategoryInput("", "#dc2626", "heart"); err == nil {
		t.Fatal("se esperaba error sin nombre")
	}
	if _, _, _, err := ValidateCategoryInput("Salud", "rojo", "heart"); err == nil {
		t.Fatal("se esperaba error con color inválido")
	}
}
