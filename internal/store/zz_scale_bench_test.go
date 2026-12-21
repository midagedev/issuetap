package store

import (
	"os"
	"testing"

	"github.com/midagedev/issuetap/internal/fixtures"
)

func BenchmarkSearchPageScale(b *testing.B) {
	p := os.Getenv("SCALE_FIXTURE")
	if p == "" {
		b.Skip("SCALE_FIXTURE unset")
	}
	doc, err := fixtures.Load(p)
	if err != nil {
		b.Fatal(err)
	}
	st := New(Options{Seed: 1})
	if err := st.Apply(doc); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := st.Search("project = SCA ORDER BY updated ASC", 1000, 100); err != nil {
			b.Fatal(err)
		}
	}
}
