package exitcode

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

const Redacted = "[REDACTED]"

type (
	Public string
	Name   string
	Path   string
	Key    string
)

type Text struct {
	format Public
	args   []any
}

func Say(format Public, args ...any) Text {
	return Text{format: format, args: args}
}

func Join(texts []Text, separator Public) Text {
	formats, args := make([]string, len(texts)), make([]any, len(texts))
	for i, text := range texts {
		formats[i], args[i] = "%s", text
	}
	return Text{format: Public(strings.Join(formats, string(separator))), args: args}
}

func List[Kind Public | Name | Path | Key](names []string) Text {
	texts := make([]Text, len(names))
	for i, name := range names {
		texts[i] = Say("%s", Kind(name))
	}
	return Join(texts, ", ")
}

func (t Text) IsZero() bool {
	return t.format == ""
}

func (t Text) Shown() string {
	return t.written(func(private any) any { return private })
}

func (t Text) Hidden(name func(private any) string) string {
	return t.written(func(private any) any { return verbatim(name(private)) })
}

func (t Text) String() string {
	return t.Hidden(func(any) string { return Redacted })
}

func (t Text) written(as func(private any) any) string {
	args := slices.Clone(t.args)
	for i, arg := range args {
		switch arg := arg.(type) {
		case Public, int, int64, float64:
		case Text:
			args[i] = verbatim(arg.written(as))
		case error:
			args[i] = verbatim(textOf(arg).written(as))
		default:
			args[i] = as(arg)
		}
	}
	return fmt.Sprintf(string(t.format), args...)
}

func textOf(err error) Text {
	var domain *Error
	if errors.As(err, &domain) {
		return domain.Message
	}
	return Say("%s", err.Error())
}

type verbatim string

func (v verbatim) Format(state fmt.State, _ rune) {
	io.WriteString(state, string(v))
}
