package api_test

import (
	"fmt"
	"testing"

	"github.com/midagedev/issuetap/internal/dialect"
	"github.com/midagedev/issuetap/internal/locale"
)

// The paged catalogs hold the rows of the plain ones, in their order.
func TestCatalogSearchPages(t *testing.T) {
	ts := testServer(t, locale.EN, dialect.Cloud)
	for _, name := range []string{"priority", "resolution"} {
		all := decodeArr(t, authGet(t, ts, "/rest/api/3/"+name))
		if len(all) < 2 {
			t.Fatalf("%s: %d rows, too few to page", name, len(all))
		}
		var got []any
		for {
			page := decode(t, authGet(t, ts, fmt.Sprintf("/rest/api/3/%s/search?startAt=%d&maxResults=1", name, len(got))))
			got = append(got, page["values"].([]any)...)
			if page["isLast"] == true || len(got) > len(all) {
				break
			}
		}
		if fmt.Sprint(got) != fmt.Sprint(all) {
			t.Errorf("%s/search pages %v, the plain list is %v", name, got, all)
		}
	}
}
