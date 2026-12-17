package domain

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	colorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	iconPattern  = regexp.MustCompile(`^[a-z0-9-]{1,30}$`)
)

// ValidateAndNormalizeSchedule validates the fields that define when activities
// are generated. It returns sorted, de-duplicated times.
func ValidateAndNormalizeSchedule(in PlanInput) (PlanInput, error) {
	out := in
	out.Title = strings.TrimSpace(in.Title)
	out.Description = strings.TrimSpace(in.Description)
	out.CategoryID = strings.TrimSpace(in.CategoryID)
	out.Timezone = strings.TrimSpace(in.Timezone)
	out.StartDate = strings.TrimSpace(in.StartDate)

	if out.Title == "" {
		return out, &ValidationError{Field: "title", Message: "El título es obligatorio."}
	}
	if utf8.RuneCountInString(out.Title) > MaxTitleRunes {
		return out, &ValidationError{Field: "title", Message: fmt.Sprintf("El título no puede superar %d caracteres.", MaxTitleRunes)}
	}
	if utf8.RuneCountInString(out.Description) > MaxDescriptionRunes {
		return out, &ValidationError{Field: "description", Message: fmt.Sprintf("La descripción no puede superar %d caracteres.", MaxDescriptionRunes)}
	}
	if _, err := time.Parse("2006-01-02", out.StartDate); err != nil {
		return out, &ValidationError{Field: "start_date", Message: "La fecha de inicio no es válida."}
	}
	if out.Timezone == "" {
		return out, &ValidationError{Field: "timezone", Message: "La zona horaria es obligatoria."}
	}
	if _, err := time.LoadLocation(out.Timezone); err != nil {
		return out, &ValidationError{Field: "timezone", Message: "La zona horaria no es válida."}
	}
	if out.DurationDays < 1 || out.DurationDays > MaxDurationDays {
		return out, &ValidationError{Field: "duration_days", Message: fmt.Sprintf("La duración debe estar entre 1 y %d días.", MaxDurationDays)}
	}
	if out.NudgeIntervalMinutes < MinNudgeInterval || out.NudgeIntervalMinutes > MaxNudgeInterval {
		return out, &ValidationError{Field: "nudge_interval_minutes", Message: fmt.Sprintf("El intervalo entre reavisos debe estar entre %d y %d minutos.", MinNudgeInterval, MaxNudgeInterval)}
	}
	if out.MaxNudges < 0 || out.MaxNudges > MaxNudges {
		return out, &ValidationError{Field: "max_nudges", Message: fmt.Sprintf("El máximo de reavisos debe estar entre 0 y %d.", MaxNudges)}
	}

	seen := map[string]bool{}
	times := make([]string, 0, len(in.Times))
	for _, raw := range in.Times {
		t := strings.TrimSpace(raw)
		parsed, err := time.Parse("15:04", t)
		if err != nil || parsed.Format("15:04") != t {
			return out, &ValidationError{Field: "times", Message: "Cada horario debe tener el formato HH:MM."}
		}
		if seen[t] {
			continue
		}
		seen[t] = true
		times = append(times, t)
	}
	if len(times) == 0 {
		return out, &ValidationError{Field: "times", Message: "Añade al menos un horario."}
	}
	if len(times) > MaxTimesPerDay {
		return out, &ValidationError{Field: "times", Message: fmt.Sprintf("Puedes añadir hasta %d horarios por recordatorio.", MaxTimesPerDay)}
	}
	sort.Strings(times)
	out.Times = times

	if out.DurationDays*len(out.Times) > MaxOccurrencesPerPlan {
		return out, &ValidationError{Field: "duration_days", Message: fmt.Sprintf("El recordatorio generaría demasiadas actividades (máximo %d).", MaxOccurrencesPerPlan)}
	}
	return out, nil
}

// GenerateOccurrences builds every activity in the plan window and also returns
// the subset that is still in the future relative to now.
func GenerateOccurrences(in PlanInput, now time.Time) (all []GeneratedOccurrence, future []GeneratedOccurrence, err error) {
	loc, err := time.LoadLocation(in.Timezone)
	if err != nil {
		return nil, nil, &ValidationError{Field: "timezone", Message: "La zona horaria no es válida."}
	}
	start, err := time.ParseInLocation("2006-01-02", in.StartDate, loc)
	if err != nil {
		return nil, nil, &ValidationError{Field: "start_date", Message: "La fecha de inicio no es válida."}
	}
	nowUTC := now.UTC()
	for day := 0; day < in.DurationDays; day++ {
		current := start.AddDate(0, 0, day)
		y, m, d := current.Date()
		for _, ts := range in.Times {
			parsed, err := time.Parse("15:04", ts)
			if err != nil {
				return nil, nil, &ValidationError{Field: "times", Message: "Cada horario debe tener el formato HH:MM."}
			}
			local := time.Date(y, m, d, parsed.Hour(), parsed.Minute(), 0, 0, loc)
			at := local.UTC().Truncate(time.Second)
			item := GeneratedOccurrence{
				LocalDate:   local.Format("2006-01-02"),
				LocalTime:   local.Format("15:04"),
				ScheduledAt: at,
			}
			all = append(all, item)
			if at.After(nowUTC) {
				future = append(future, item)
			}
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].ScheduledAt.Before(all[j].ScheduledAt) })
	sort.SliceStable(future, func(i, j int) bool { return future[i].ScheduledAt.Before(future[j].ScheduledAt) })
	return all, future, nil
}

// StartDateIsPast reports whether startDate is strictly before today in the
// plan's timezone.
func StartDateIsPast(startDate, timezone string, now time.Time) bool {
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		loc = time.UTC
	}
	start, err := time.ParseInLocation("2006-01-02", startDate, loc)
	if err != nil {
		return false
	}
	localNow := now.In(loc)
	today := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
	return start.Before(today)
}

// IsQuietHours checks whether now falls inside the user's quiet window in the
// given timezone. Equal start/end means quiet hours are disabled.
func IsQuietHours(now time.Time, timezone, quietStart, quietEnd string) bool {
	loc, err := time.LoadLocation(timezone)
	if err != nil || timezone == "" {
		loc = time.UTC
	}
	start, okStart := parseClockMinutes(quietStart)
	end, okEnd := parseClockMinutes(quietEnd)
	if !okStart || !okEnd || start == end {
		return false
	}
	local := now.In(loc)
	current := local.Hour()*60 + local.Minute()
	if start < end {
		return current >= start && current < end
	}
	return current >= start || current < end
}

func parseClockMinutes(value string) (int, bool) {
	parsed, err := time.Parse("15:04", strings.TrimSpace(value))
	if err != nil {
		return 0, false
	}
	return parsed.Hour()*60 + parsed.Minute(), true
}

func ValidClock(value string) bool {
	trimmed := strings.TrimSpace(value)
	parsed, err := time.Parse("15:04", trimmed)
	return err == nil && parsed.Format("15:04") == trimmed
}

func ValidateCategoryInput(name, color, icon string) (string, string, string, error) {
	name = strings.TrimSpace(name)
	color = strings.ToLower(strings.TrimSpace(color))
	icon = strings.ToLower(strings.TrimSpace(icon))
	if name == "" {
		return "", "", "", &ValidationError{Field: "name", Message: "El nombre de la categoría es obligatorio."}
	}
	if utf8.RuneCountInString(name) > MaxCategoryNameRunes {
		return "", "", "", &ValidationError{Field: "name", Message: fmt.Sprintf("El nombre no puede superar %d caracteres.", MaxCategoryNameRunes)}
	}
	if color == "" || !colorPattern.MatchString(color) {
		return "", "", "", &ValidationError{Field: "color", Message: "El color debe tener formato hexadecimal, por ejemplo #0f766e."}
	}
	if icon == "" || !iconPattern.MatchString(icon) {
		return "", "", "", &ValidationError{Field: "icon", Message: "El icono no es válido."}
	}
	return name, strings.ToLower(color), strings.ToLower(icon), nil
}

// FormatLocalDate renders a date like "17 dic 2026" for Telegram messages.
func FormatLocalDate(localDate string) string {
	parsed, err := time.Parse("2006-01-02", localDate)
	if err != nil {
		return localDate
	}
	months := []string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}
	return fmt.Sprintf("%d %s %d", parsed.Day(), months[parsed.Month()-1], parsed.Year())
}
