package exitcode

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"syscall"
	"testing"
)

func named(private any) string {
	return fmt.Sprintf("<%T>", private)
}

func TestATextHidesWhatNobodySaidIsPublic(t *testing.T) {
	domain := New(Data, CodeUnknownSample, Say("no sample %q in %s", Name("S1"), Public("qc")), "")
	tests := []struct {
		name          string
		text          Text
		shown, hidden string
	}{
		{"fixed text", Say("drop the %% sign"), "drop the % sign", "drop the % sign"},
		{"a name that is public", Say("%s, %q", Public("qc"), Public("a b")), `qc, "a b"`, `qc, "a b"`},
		{"counts", Say("%d of %d, %v", 1, int64(2), 0.5), "1 of 2, 0.5", "1 of 2, 0.5"},
		{"a name that nobody classified", Say("%s, %q", "S1", "a b"), `S1, "a b"`, "<string>, <string>"},
		{"another type", Say("%v", []string{"S1"}), "[S1]", "<[]string>"},
		{"each kind of name", Say("%s %q %v", Name("S1"), Path("a/b"), Key("[]")), `S1 "a/b" []`, "<exitcode.Name> <exitcode.Path> <exitcode.Key>"},
		{"a text in another", Say("line %d: %s", 3, Say("%s of %s", Name("S1"), Public("qc"))), "line 3: S1 of qc", "line 3: <exitcode.Name> of qc"},
		{"an error of Scribo", Say("not closed: %v", fmt.Errorf("x: %w", domain)), `not closed: no sample "S1" in qc`, "not closed: no sample <exitcode.Name> in qc"},
		{"another error", Say("cannot read: %v", errors.New("open S1: denied")), "cannot read: open S1: denied", "cannot read: <exitcode.Reported>"},
		{"an error of the system", Say("cannot read: %v", &fs.PathError{Op: "open", Path: "S1", Err: syscall.ENOSPC}), "cannot read: open S1: no space left on device", "cannot read: no space left on device"},
		{"what another program said", Say("%s, %q", Reported{"bad S1", "bad"}, Reported{"bad S1", "bad"}), `bad S1, "bad S1"`, "bad, bad"},
		{"what another program said, all of it private", Say("%v", Reported{Text: "bad S1"}), "bad S1", "<exitcode.Reported>"},
		{"texts together", Join([]Text{Say("%s", Name("S1")), Say("100%%")}, "; "), "S1; 100%", "<exitcode.Name>; 100%"},
		{"names together", List[Path]([]string{"a", "b%d"}), "a, b%d", "<exitcode.Path>, <exitcode.Path>"},
		{"no name", List[Name](nil), "", ""},
		{"nothing", Text{}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.text.Shown(); got != tt.shown {
				t.Errorf("Shown() = %q, want %q", got, tt.shown)
			}
			if got := tt.text.Hidden(named); got != tt.hidden {
				t.Errorf("Hidden() = %q, want %q", got, tt.hidden)
			}
			if got := tt.text.IsZero(); got != (tt.shown == "") {
				t.Errorf("IsZero() = %v of %q", got, tt.shown)
			}
		})
	}
}

func TestAMessagePrintedByAccidentHasNoName(t *testing.T) {
	text := Say("no sample %q in %s", Name("S1"), Public("qc"))
	printed := []any{
		text, New(Data, CodeUnknownSample, text, ""), Warning{CodeUnknownSample, text, text},
		In(Path("S1.tsv"), New(Data, CodeUnknownSample, text, "")),
	}
	for _, value := range printed {
		for _, verb := range []string{"%v", "%+v", "%s"} {
			if got := fmt.Sprintf(verb, value); strings.Contains(got, "S1") || !strings.Contains(got, Redacted) || !strings.Contains(got, "qc") {
				t.Errorf("%s of a %T prints %q", verb, value, got)
			}
		}
	}
}

func TestInSaysWhereAndKeepsTheRest(t *testing.T) {
	refused := &Error{Status: Data, Code: CodeInvalidValue, Message: Say("%q is not a number", "x"), Context: Say("record %s", Key("[]"))}
	var got *Error
	if !errors.As(In(Path("a.tsv"), refused), &got) || got.Status != Data || got.Code != CodeInvalidValue {
		t.Fatalf("In() = %+v, want the status and the code of %+v", got, refused)
	}
	if want := "ERROR [invalid_value]: a.tsv: \"x\" is not a number\n→ record []\n"; got.Format(Text.Shown) != want {
		t.Errorf("Format() = %q, want %q", got.Format(Text.Shown), want)
	}
	if other := errors.New("disk on fire"); In(Path("a.tsv"), other) != other {
		t.Error("In() changed an error that is not of Scribo")
	}
}
