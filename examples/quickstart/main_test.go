package main

import (
	"os"
	"strings"
	"testing"
)

func Example() {
	main()
	// Output:
	// 42
	// Ship 42 items.
}

func TestPublishedExample(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../../README.md", "../../site/content/docs/getting-started.md"} {
		page, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(page), string(src)) {
			t.Errorf("%s is out of sync with the executable example", name)
		}
	}
}
