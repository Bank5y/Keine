package dict

import (
	"encoding/json"
	"io"
	"os"
)

func marshalJSONOrEmpty[T any](items []T) ([]byte, error) {
	if len(items) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal(items)
}

func newUnlinkedTemp(pattern string) (*os.File, error) {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return nil, err
	}
	_ = os.Remove(f.Name())
	return f, nil
}

type byteBudget struct {
	limit    int64
	used     int64
	exceeded bool
}

func (b *byteBudget) reader(r io.Reader, tooLarge error) *limitedReader {
	return &limitedReader{r: r, budget: b, tooLarge: tooLarge}
}

// limitedReader enforces a cumulative byte budget across one or more streams,
// returning tooLarge once more than budget.limit bytes are read.
type limitedReader struct {
	r        io.Reader
	budget   *byteBudget
	tooLarge error
}

func newLimitedReader(r io.Reader, limit int64, tooLarge error) *limitedReader {
	return (&byteBudget{limit: limit}).reader(r, tooLarge)
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.budget.exceeded {
		return 0, l.tooLarge
	}
	if len(p) == 0 {
		return 0, nil
	}
	rem := l.budget.limit - l.budget.used
	if rem <= 0 {
		if rem < 0 {
			l.budget.exceeded = true
			return 0, l.tooLarge
		}
		// At exact budget boundary, probe 1 byte so an exact-limit stream hits EOF cleanly.
		var one [1]byte
		n, err := l.r.Read(one[:])
		if n > 0 || err == nil {
			l.budget.used += int64(n)
			l.budget.exceeded = true
			return 0, l.tooLarge
		}
		return 0, err
	}
	if int64(len(p)) > rem+1 {
		p = p[:rem+1]
	}
	n, err := l.r.Read(p)
	l.budget.used += int64(n)
	if l.budget.used > l.budget.limit {
		l.budget.exceeded = true
		n -= int(l.budget.used - l.budget.limit)
		l.budget.used = l.budget.limit
		return n, l.tooLarge
	}
	return n, err
}
