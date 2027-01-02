package rules

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/colligo-go/scribo/internal/exitcode"
	"lukechampine.com/blake3"
)

const (
	FileName = "scribo.rules.toml"
	hashSize = 32
)

func Parse(content []byte) ([]Rule, error) {
	if !utf8.Valid(content) {
		return nil, exitcode.New(exitcode.File, exitcode.CodeInvalidRules, exitcode.Say("the rules file is not valid UTF-8"), "")
	}
	var tables []map[string]string
	var lines []int
	number := 0
	for line := range strings.Lines(string(content)) {
		number++
		line = strings.Trim(strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"), " \t")
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' {
			if !isRuleHeader(line) {
				return nil, invalid(number, "only [[rule]] is known here, not "+strconv.Quote(line), "")
			}
			tables = append(tables, map[string]string{})
			lines = append(lines, number)
			continue
		}
		key, value, err := assignment(line)
		if err != "" {
			return nil, invalid(number, err, `each line of a rule is table = "..." or check = "..."`)
		}
		if len(tables) == 0 {
			return nil, invalid(number, key+" is outside a rule", "start each rule with [[rule]]")
		}
		current := tables[len(tables)-1]
		if key != "table" && key != "check" {
			return nil, invalid(number, "a rule has no "+strconv.Quote(key), "a rule has a table and a check")
		}
		if _, repeated := current[key]; repeated {
			return nil, invalid(number, key+" is given twice in one rule", "start each rule with [[rule]]")
		}
		current[key] = value
	}

	parsed := make([]Rule, len(tables))
	for i, table := range tables {
		for _, key := range []string{"table", "check"} {
			if table[key] == "" {
				return nil, invalid(lines[i], "the rule has no "+key, "a rule has a table and a check")
			}
		}
		rule, problem := parseCheck(table["check"])
		if problem != "" {
			return nil, invalid(lines[i], fmt.Sprintf("check %q: %s", table["check"], problem),
				"a check is FIELD <= input.reads, FIELD <= input.bases, FIELD <= OTHER_FIELD or FIELD in [MIN, MAX]")
		}
		rule.Table, rule.Line = table["table"], lines[i]
		parsed[i] = rule
	}
	return parsed, nil
}

func invalid(line int, message string, context exitcode.Public) *exitcode.Error {
	return exitcode.New(exitcode.File, exitcode.CodeInvalidRules, exitcode.Say("line %d: %s", line, message), context)
}

func isRuleHeader(line string) bool {
	rest, opened := strings.CutPrefix(line, "[[")
	name, rest, closed := strings.Cut(rest, "]]")
	return opened && closed && strings.Trim(name, " \t") == "rule" && onlyComment(rest)
}

func onlyComment(rest string) bool {
	rest = strings.TrimLeft(rest, " \t")
	return rest == "" || rest[0] == '#'
}

func assignment(line string) (key, value, problem string) {
	key, rest, found := strings.Cut(line, "=")
	key = strings.TrimRight(key, " \t")
	if !found || key == "" {
		return "", "", strconv.Quote(line) + " is not an assignment"
	}
	rest = strings.TrimLeft(rest, " \t")
	if rest == "" || rest[0] != '"' && rest[0] != '\'' {
		return "", "", "the value of " + key + " must be a string in quotes"
	}
	end := closingQuote(rest)
	if end < 0 {
		return "", "", "the string of " + key + " has no closing quote"
	}
	if !onlyComment(rest[end+1:]) {
		return "", "", "text after the string of " + key
	}
	value = rest[1:end]
	if strings.ContainsFunc(value, func(r rune) bool { return r < ' ' && r != '\t' || r == 0x7f }) {
		return "", "", "the string of " + key + " holds a control character"
	}
	if rest[0] == '"' {
		value, problem = unescape(value)
	}
	return key, value, problem
}

func closingQuote(text string) int {
	for i := 1; i < len(text); i++ {
		switch {
		case text[i] == '\\' && text[0] == '"':
			i++
		case text[i] == text[0]:
			return i
		}
	}
	return -1
}

func unescape(text string) (string, string) {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' {
			out.WriteByte(text[i])
			continue
		}
		i++
		if text[i] != '"' && text[i] != '\\' {
			return "", `only \" and \\ are escapes here; a string in single quotes takes everything as it is`
		}
		out.WriteByte(text[i])
	}
	return out.String(), ""
}

func Hash(rules []Rule) (string, error) {
	if len(rules) == 0 {
		return "", nil
	}
	pairs := make([][2]string, len(rules))
	for i, rule := range rules {
		pairs[i] = [2]string{rule.Table, rule.Check}
	}
	slices.SortFunc(pairs, func(a, b [2]string) int { return slices.Compare(a[:], b[:]) })
	pairs = slices.Compact(pairs)

	var canonical bytes.Buffer
	encoder := json.NewEncoder(&canonical)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(pairs); err != nil {
		return "", err
	}
	sum := blake3.Sum256(bytes.TrimSuffix(canonical.Bytes(), []byte("\n")))
	return hex.EncodeToString(sum[:]), nil
}
