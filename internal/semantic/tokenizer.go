package semantic

import (
	"errors"
	"strings"
	"unicode"
)

// WordPieceTokenizer tokenizes text using a BERT-compatible vocab.txt.
type WordPieceTokenizer struct {
	vocab map[string]int
	unkID int
	clsID int
	sepID int
}

// NewWordPieceTokenizerFromBytes parses a newline-delimited vocab.txt.
func NewWordPieceTokenizerFromBytes(raw []byte) (*WordPieceTokenizer, error) {
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	vocab := make(map[string]int, len(lines))
	idx := 0
	for _, line := range lines {
		tok := strings.TrimRight(line, "\r\n")
		if tok == "" {
			continue
		}
		vocab[tok] = idx
		idx++
	}
	if len(vocab) == 0 {
		return nil, errors.New("semantic: empty vocab.txt")
	}
	unkID, okUnk := vocab["[UNK]"]
	clsID, okCls := vocab["[CLS]"]
	sepID, okSep := vocab["[SEP]"]
	if !okUnk || !okCls || !okSep {
		return nil, errors.New("semantic: vocab.txt missing [UNK], [CLS], or [SEP]")
	}
	return &WordPieceTokenizer{
		vocab: vocab,
		unkID: unkID,
		clsID: clsID,
		sepID: sepID,
	}, nil
}

// Encode converts text into token IDs bounded by maxLen, wrapped in [CLS] ... [SEP].
func (t *WordPieceTokenizer) Encode(text string, maxLen int) []int {
	if maxLen < 2 {
		maxLen = 2
	}
	ids := make([]int, 0, 32)
	ids = append(ids, t.clsID)

	for _, word := range basicTokenize(text) {
		for _, subID := range t.wordPiece(word) {
			if len(ids) >= maxLen-1 {
				break
			}
			ids = append(ids, subID)
		}
		if len(ids) >= maxLen-1 {
			break
		}
	}
	ids = append(ids, t.sepID)
	return ids
}

func basicTokenize(text string) []string {
	var tokens []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, strings.ToLower(cur.String()))
			cur.Reset()
		}
	}
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			flush()
		case unicode.IsPunct(r) || unicode.IsSymbol(r):
			flush()
			tokens = append(tokens, strings.ToLower(string(r)))
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return tokens
}

func (t *WordPieceTokenizer) wordPiece(word string) []int {
	if word == "" {
		return nil
	}
	if len(word) > 100 {
		return []int{t.unkID}
	}
	runes := []rune(word)
	var out []int
	start := 0
	for start < len(runes) {
		end := len(runes)
		matched := -1
		for end > start {
			sub := string(runes[start:end])
			if start > 0 {
				sub = "##" + sub
			}
			if id, ok := t.vocab[sub]; ok {
				matched = id
				break
			}
			end--
		}
		if matched < 0 {
			return []int{t.unkID}
		}
		out = append(out, matched)
		start = end
	}
	return out
}
