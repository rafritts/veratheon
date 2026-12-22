package rules

// Finding is what the checked: line says about Rules. It always states the
// count, so a clean result reads "2 checked, ok" and never as silence:
//
//	none apply here
//	2 checked, ok
//	1 broken, declared (reason recorded)
//	3 checked, 1 broken, declared (reason recorded)
//
// declared says the broken Rules were declared; recorded is false for a
// dry run, where the reason would be recorded but is not.
func Finding(rs []Result, declared, recorded bool) string {
	if len(rs) == 0 {
		return "none apply here"
	}
	checked, broken := len(rs), len(BrokenOnes(rs))
	var s string
	switch {
	case broken == 0:
		s = itoa(checked) + " checked, ok"
	case broken == checked:
		s = itoa(broken) + " broken"
	default:
		s = itoa(checked) + " checked, " + itoa(broken) + " broken"
	}
	if broken > 0 && declared {
		if recorded {
			s += ", declared (reason recorded)"
		} else {
			s += ", declared (reason would be recorded)"
		}
	}
	return s
}
