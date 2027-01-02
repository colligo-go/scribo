package exitcode

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"syscall"
)

const Redacted = "[REDACTED]"

type (
	Public string
	Name   string
	Path   string
	Key    string
)

type Reported struct {
	Text   string
	Public Public
}

func (r Reported) String() string {
	return r.Text
}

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
	return t.written(func(private any) any {
		if reported, ok := private.(Reported); ok && reported.Public != "" {
			return verbatim(reported.Public)
		}
		return verbatim(name(private))
	})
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
	reported := Reported{Text: err.Error()}
	var system syscall.Errno
	if errors.As(err, &system) {
		reported.Public = Public(system.Error())
	}
	return Say("%s", reported)
}

type verbatim string

func (v verbatim) Format(state fmt.State, _ rune) {
	io.WriteString(state, string(v))
}
