// Package testui extracts view data for HTTP integration tests of the embedded UI.
package testui

import (
	"encoding/json"
	"html"
	"regexp"
)

func Field(body, key string) string {
	m := regexp.MustCompile(`data-view="([^"]*)"`).FindStringSubmatch(body)
	if len(m) != 2 {
		return ""
	}
	var view map[string]any
	if json.Unmarshal([]byte(html.UnescapeString(m[1])), &view) != nil {
		return ""
	}
	value, _ := view[key].(string)
	return value
}
