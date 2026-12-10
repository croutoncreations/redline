package domain

import "fmt"

// ValidateSuggestionSchedule keeps discovery jobs explicit and prevents an empty
// discovery result from creating a tight recurring loop.
func ValidateSuggestionSchedule(t Task) error {
	switch t.SuggestionSchedule {
	case "":
		if t.SuggestionResolution != "" {
			return fmt.Errorf("suggestion_resolution requires after_resolved scheduling")
		}
	case "once":
		if t.Type != OneOff {
			return fmt.Errorf("once suggestion discovery requires one_off type")
		}
	case "interval", "after_resolved":
		if t.Type != Recurring || t.MinInterval <= 0 {
			return fmt.Errorf("recurring suggestion discovery requires recurring type and a positive min_interval")
		}
	default:
		return fmt.Errorf("suggestion_schedule must be once, interval, or after_resolved")
	}
	if t.SuggestionSchedule != "after_resolved" && t.SuggestionResolution != "" {
		return fmt.Errorf("suggestion_resolution requires after_resolved scheduling")
	}
	if t.SuggestionResolution != "" && t.SuggestionResolution != "queued" && t.SuggestionResolution != "completed" {
		return fmt.Errorf("suggestion_resolution must be queued or completed")
	}
	if t.SuggestionSchedule != "" && t.FiresaleMinInterval != 0 {
		return fmt.Errorf("suggestion discovery uses min_interval in every capacity tier")
	}
	return nil
}
