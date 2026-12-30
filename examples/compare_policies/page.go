package main

import (
	"bytes"
	_ "embed"
	"html/template"
)

//go:embed page.html
var layout string

var comparison = template.Must(template.New("page").Parse(layout))

func render(p page) ([]byte, error) {
	var buf bytes.Buffer
	if err := comparison.Execute(&buf, p); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
