package alerts

// alertStateTransitions is the complete persisted alert-state graph. Self
// transitions are allowed because each evaluation refreshes the latest value
// and timestamp even when the logical state has not changed.
var alertStateTransitions = map[string]map[string]bool{
	"OK":       {"OK": true, "PENDING": true},
	"PENDING":  {"OK": true, "PENDING": true, "FIRING": true},
	"FIRING":   {"FIRING": true, "OK": true},
	"RESOLVED": {"RESOLVED": true, "PENDING": true},
}

func canTransitionAlertState(from, to string) bool {
	return alertStateTransitions[from][to]
}
