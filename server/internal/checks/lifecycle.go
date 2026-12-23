package checks

// checkStateTransitions includes threshold-driven pending and recovery states.
var checkStateTransitions = map[string]map[string]bool{
	"OK":      {"OK": true, "PENDING": true, "FAILING": true},
	"PENDING": {"OK": true, "PENDING": true, "FAILING": true},
	"FAILING": {"FAILING": true, "OK": true},
}

func canTransitionCheckState(from, to string) bool {
	return checkStateTransitions[from][to]
}
