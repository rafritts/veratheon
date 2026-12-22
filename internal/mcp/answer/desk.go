package answer

// AskForGrant is the fix a refusal for a missing Grant carries: the desk
// call that files the request, with the exact Grant, so that the librarian
// or the human can grant it in one call. missing is as a decision says it:
// "write on finance/", "read on table leads".
func AskForGrant(missing string) Call {
	return C("desk", "file", "ask", "I need the Grant for "+missing, "want", missing, "why", "…")
}
