package search

// Stop-words carry no meaning of their own in a search; a sentence like
// "where do we keep the on-call rota" is searched as "on-call rota". They
// are kept when quoted, when joined to another word ("on-call"), and when
// a query has nothing else.
var stop = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range []string{
		"a", "an", "the", "and", "or", "but", "nor", "of", "in", "on", "at", "to", "for", "from", "by", "with",
		"about", "into", "onto", "over", "under", "as", "than", "then", "so", "if", "is", "are", "was", "were",
		"be", "been", "being", "am", "do", "does", "did", "doing", "done", "have", "has", "had", "having",
		"i", "me", "my", "we", "us", "our", "ours", "you", "your", "he", "she", "it", "its", "they", "them",
		"their", "this", "that", "these", "those", "there", "here", "what", "which", "who", "whom", "whose",
		"where", "when", "why", "how", "can", "could", "should", "would", "will", "shall", "may", "might",
		"must", "any", "some", "all", "each", "every", "no", "not", "only", "also", "just", "very", "too",
		"more", "most", "much", "many", "other", "such", "same", "own", "up", "down", "out", "off", "again",
		"please", "find", "show", "tell", "give", "get", "look", "looking", "search", "need", "want", "know",
		"anything", "something", "everything", "thing", "things", "info", "information", "details", "via",
		"whats", "wheres", "hows", "s", "t", "don", "doesn", "isn", "aren", "re", "ve", "ll", "d", "m",
	} {
		m[w] = true
	}
	return m
}()

// IsStop says whether a folded word is a stop-word.
func IsStop(w string) bool { return stop[w] }
