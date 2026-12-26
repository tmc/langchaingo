package pgfilter_test

import (
	"fmt"
	"log"

	"github.com/tmc/langchaingo/vectorstores/internal/pgfilter"
)

func ExampleWhere() {
	filters := map[string]any{"kind": "city", "area": 1800}
	where, args, err := pgfilter.Where(filters, []string{"area"}, "props", 2)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(where)
	fmt.Printf("%d %d %s %s\n", args[0], args[1], args[2], args[3])
	// Output:
	// WHERE "area" = $2 AND ("props"::jsonb -> $3::text) = $4::jsonb
	// 2 1800 kind "city"
}

func ExampleMetadata() {
	fmt.Println(pgfilter.Metadata("props"))
	fmt.Println(pgfilter.Metadata(""))
	// Output:
	// COALESCE("props"::text, '{}')
	// '{}'::text
}
