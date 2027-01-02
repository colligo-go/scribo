package cli

import (
	"fmt"
	"io"
	"regexp"
	"time"
)

var lineBreaks = regexp.MustCompile(`\s*\n\s*`)

func statementsTo(stderr io.Writer) func(statement string, took time.Duration) {
	return func(statement string, took time.Duration) {
		fmt.Fprintf(stderr, "DEBUG %.3f ms: %s\n", took.Seconds()*1000, lineBreaks.ReplaceAllString(statement, " "))
	}
}
