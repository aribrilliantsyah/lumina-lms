package community

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"lms/internal/compat"
	"lms/internal/document"
)

// This file evaluates LMS Badge conditions. Frappe runs them with
// frappe.safe_eval(condition, None, {"doc": doc.as_dict()}); the LMS UI documents
// them as expressions over `doc` such as `doc.progress == 100`. We support the
// safe Python subset those conditions use: doc.<field> / doc["field"] / doc.get("field"),
// literals (numbers, strings, True/False/None, lists, dicts), comparisons (== != < <= > >= in, not in),
// and/or/not, + - * /, and parentheses. Anything else is a syntax error.

type tok struct {
	kind string // num, str, ident, op, eof
	val  string
}

func lex(src string) ([]tok, error) {
	var out []tok
	r := []rune(src)
	for i := 0; i < len(r); {
		c := r[i]
		switch {
		case unicode.IsSpace(c):
			i++
		case unicode.IsDigit(c) || (c == '.' && i+1 < len(r) && unicode.IsDigit(r[i+1])):
			j := i
			for j < len(r) && (unicode.IsDigit(r[j]) || r[j] == '.' || r[j] == '_') {
				j++
			}
			out = append(out, tok{"num", strings.ReplaceAll(string(r[i:j]), "_", "")})
			i = j
		case c == '"' || c == '\'':
			j := i + 1
			var sb strings.Builder
			for ; j < len(r) && r[j] != c; j++ {
				if r[j] == '\\' && j+1 < len(r) {
					j++
				}
				sb.WriteRune(r[j])
			}
			if j >= len(r) {
				return nil, fmt.Errorf("unterminated string")
			}
			out = append(out, tok{"str", sb.String()})
			i = j + 1
		case unicode.IsLetter(c) || c == '_':
			j := i
			for j < len(r) && (unicode.IsLetter(r[j]) || unicode.IsDigit(r[j]) || r[j] == '_') {
				j++
			}
			out = append(out, tok{"ident", string(r[i:j])})
			i = j
		default:
			if i+1 < len(r) {
				two := string(r[i : i+2])
				if two == "==" || two == "!=" || two == "<=" || two == ">=" {
					out = append(out, tok{"op", two})
					i += 2
					continue
				}
			}
			if strings.ContainsRune("<>()[]{}:.,+-*/%", c) {
				out = append(out, tok{"op", string(c)})
				i++
				continue
			}
			return nil, fmt.Errorf("unexpected %q", c)
		}
	}
	return append(out, tok{kind: "eof"}), nil
}

// node is an AST node evaluated against a doc.
type node func(doc document.Doc) (any, error)

type parser struct {
	t []tok
	i int
}

func (p *parser) peek() tok { return p.t[p.i] }
func (p *parser) next() tok { t := p.t[p.i]; p.i++; return t }
func (p *parser) isOp(v string) bool {
	t := p.peek()
	return (t.kind == "op" || t.kind == "ident") && t.val == v
}
func (p *parser) expect(v string) error {
	if !p.isOp(v) {
		return fmt.Errorf("expected %q", v)
	}
	p.i++
	return nil
}

// parseCondition compiles a badge condition; used for validation and evaluation.
func parseCondition(src string) (node, error) {
	t, err := lex(src)
	if err != nil {
		return nil, err
	}
	p := &parser{t: t}
	n, err := p.or()
	if err != nil {
		return nil, err
	}
	if p.peek().kind != "eof" {
		return nil, fmt.Errorf("unexpected %q", p.peek().val)
	}
	return n, nil
}

func (p *parser) or() (node, error) {
	l, err := p.and()
	for err == nil && p.isOp("or") {
		p.i++
		var r node
		if r, err = p.and(); err == nil {
			a, b := l, r
			l = func(d document.Doc) (any, error) {
				v, err := a(d)
				if err != nil || truthy(v) {
					return v, err
				}
				return b(d)
			}
		}
	}
	return l, err
}

func (p *parser) and() (node, error) {
	l, err := p.not()
	for err == nil && p.isOp("and") {
		p.i++
		var r node
		if r, err = p.not(); err == nil {
			a, b := l, r
			l = func(d document.Doc) (any, error) {
				v, err := a(d)
				if err != nil || !truthy(v) {
					return v, err
				}
				return b(d)
			}
		}
	}
	return l, err
}

func (p *parser) not() (node, error) {
	if p.isOp("not") {
		p.i++
		n, err := p.not()
		if err != nil {
			return nil, err
		}
		return func(d document.Doc) (any, error) {
			v, err := n(d)
			return !truthy(v), err
		}, nil
	}
	return p.cmp()
}

func (p *parser) cmp() (node, error) {
	l, err := p.arith()
	if err != nil {
		return nil, err
	}
	for {
		op := ""
		switch {
		case p.isOp("==") || p.isOp("!=") || p.isOp("<") || p.isOp(">") || p.isOp("<=") || p.isOp(">=") || p.isOp("in"):
			op = p.next().val
		case p.isOp("not") && p.t[p.i+1].val == "in":
			p.i += 2
			op = "not in"
		default:
			return l, nil
		}
		r, err := p.arith()
		if err != nil {
			return nil, err
		}
		a, b := l, r
		l = func(d document.Doc) (any, error) {
			x, err := a(d)
			if err != nil {
				return nil, err
			}
			y, err := b(d)
			if err != nil {
				return nil, err
			}
			return compare(op, x, y)
		}
	}
}

func (p *parser) arith() (node, error) {
	l, err := p.term()
	for err == nil && (p.isOp("+") || p.isOp("-")) {
		op := p.next().val
		var r node
		if r, err = p.term(); err == nil {
			l = binary(op, l, r)
		}
	}
	return l, err
}

func (p *parser) term() (node, error) {
	l, err := p.unary()
	for err == nil && (p.isOp("*") || p.isOp("/") || p.isOp("%")) {
		op := p.next().val
		var r node
		if r, err = p.unary(); err == nil {
			l = binary(op, l, r)
		}
	}
	return l, err
}

func (p *parser) unary() (node, error) {
	if p.isOp("-") {
		p.i++
		n, err := p.unary()
		if err != nil {
			return nil, err
		}
		return func(d document.Doc) (any, error) {
			v, err := n(d)
			f, ok := number(v)
			if err == nil && !ok {
				err = fmt.Errorf("bad operand for unary -")
			}
			return -f, err
		}, nil
	}
	return p.postfix()
}

func (p *parser) postfix() (node, error) {
	t := p.next()
	var n node
	switch t.kind {
	case "num":
		f, err := strconv.ParseFloat(t.val, 64)
		if err != nil {
			return nil, err
		}
		n = func(document.Doc) (any, error) { return f, nil }
	case "str":
		s := t.val
		n = func(document.Doc) (any, error) { return s, nil }
	case "ident":
		switch t.val {
		case "True":
			n = func(document.Doc) (any, error) { return true, nil }
		case "False":
			n = func(document.Doc) (any, error) { return false, nil }
		case "None":
			n = func(document.Doc) (any, error) { return nil, nil }
		case "doc":
			n = func(d document.Doc) (any, error) { return d, nil }
		default:
			return nil, fmt.Errorf("name %q is not defined", t.val)
		}
	case "op":
		switch t.val {
		case "(":
			inner, err := p.or()
			if err != nil {
				return nil, err
			}
			if err := p.expect(")"); err != nil {
				return nil, err
			}
			n = inner
		case "[":
			var items []node
			for !p.isOp("]") {
				it, err := p.or()
				if err != nil {
					return nil, err
				}
				items = append(items, it)
				if !p.isOp(",") {
					break
				}
				p.i++
			}
			if err := p.expect("]"); err != nil {
				return nil, err
			}
			n = func(d document.Doc) (any, error) {
				out := make([]any, len(items))
				for i, it := range items {
					v, err := it(d)
					if err != nil {
						return nil, err
					}
					out[i] = v
				}
				return out, nil
			}
		case "{":
			d, err := p.dict()
			if err != nil {
				return nil, err
			}
			n = d
		default:
			return nil, fmt.Errorf("unexpected %q", t.val)
		}
	default:
		return nil, fmt.Errorf("unexpected end of expression")
	}
	for {
		switch {
		case p.isOp("."):
			p.i++
			name := p.next()
			if name.kind != "ident" {
				return nil, fmt.Errorf("expected attribute name")
			}
			if name.val == "get" && p.isOp("(") {
				p.i++
				key, err := p.or()
				if err != nil {
					return nil, err
				}
				if err := p.expect(")"); err != nil {
					return nil, err
				}
				n = attr(n, key)
				continue
			}
			field := name.val
			n = attr(n, func(document.Doc) (any, error) { return field, nil })
		case p.isOp("["):
			p.i++
			key, err := p.or()
			if err != nil {
				return nil, err
			}
			if err := p.expect("]"); err != nil {
				return nil, err
			}
			n = attr(n, key)
		default:
			return n, nil
		}
	}
}

// dict parses a {key: value, ...} literal (Manual Assignment JSON conditions are
// also valid Python dict literals, and eval_condition sees them that way).
func (p *parser) dict() (node, error) {
	var keys, vals []node
	for !p.isOp("}") {
		k, err := p.or()
		if err != nil {
			return nil, err
		}
		if err := p.expect(":"); err != nil {
			return nil, err
		}
		v, err := p.or()
		if err != nil {
			return nil, err
		}
		keys, vals = append(keys, k), append(vals, v)
		if !p.isOp(",") {
			break
		}
		p.i++
	}
	if err := p.expect("}"); err != nil {
		return nil, err
	}
	return func(d document.Doc) (any, error) {
		out := document.Doc{}
		for i := range keys {
			k, err := keys[i](d)
			if err != nil {
				return nil, err
			}
			v, err := vals[i](d)
			if err != nil {
				return nil, err
			}
			out[document.ToString(k)] = v
		}
		return out, nil
	}, nil
}

func attr(obj, key node) node {
	return func(d document.Doc) (any, error) {
		o, err := obj(d)
		if err != nil {
			return nil, err
		}
		k, err := key(d)
		if err != nil {
			return nil, err
		}
		m, ok := o.(document.Doc)
		if !ok {
			return nil, fmt.Errorf("value is not subscriptable")
		}
		return m[document.ToString(k)], nil
	}
}

func binary(op string, a, b node) node {
	return func(d document.Doc) (any, error) {
		x, err := a(d)
		if err != nil {
			return nil, err
		}
		y, err := b(d)
		if err != nil {
			return nil, err
		}
		if op == "+" {
			if xs, ok := x.(string); ok {
				if ys, ok := y.(string); ok {
					return xs + ys, nil
				}
			}
		}
		f, ok1 := number(x)
		g, ok2 := number(y)
		if !ok1 || !ok2 {
			return nil, fmt.Errorf("unsupported operand types for %s", op)
		}
		switch op {
		case "+":
			return f + g, nil
		case "-":
			return f - g, nil
		case "*":
			return f * g, nil
		}
		if g == 0 {
			return nil, fmt.Errorf("division by zero")
		}
		if op == "%" {
			return float64(int64(f) % int64(g)), nil
		}
		return f / g, nil
	}
}

// number normalises numeric values (store ints/floats, Check 0/1, bools).
func number(v any) (float64, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case float64, float32, int, int64, int32, int16:
		return document.ToFloat(x), true
	}
	return 0, false
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case document.Doc:
		return len(x) > 0
	}
	if f, ok := number(v); ok {
		return f != 0
	}
	return true
}

func valueString(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case compat.Date, compat.Datetime:
		b, _ := x.(interface{ MarshalJSON() ([]byte, error) }).MarshalJSON()
		return strings.Trim(string(b), `"`), true
	}
	return "", false
}

func equal(x, y any) bool {
	if f, ok := number(x); ok {
		g, ok := number(y)
		return ok && f == g
	}
	if s, ok := valueString(x); ok {
		t, ok := valueString(y)
		return ok && s == t
	}
	return x == nil && y == nil
}

func compare(op string, x, y any) (any, error) {
	switch op {
	case "==":
		return equal(x, y), nil
	case "!=":
		return !equal(x, y), nil
	case "in", "not in":
		found := false
		switch c := y.(type) {
		case []any:
			for _, e := range c {
				found = found || equal(x, e)
			}
		case string:
			s, ok := x.(string)
			if !ok {
				return nil, fmt.Errorf("'in <string>' requires string as left operand")
			}
			found = strings.Contains(c, s)
		default:
			return nil, fmt.Errorf("argument is not iterable")
		}
		return found == (op == "in"), nil
	}
	if f, ok := number(x); ok {
		if g, ok := number(y); ok {
			return orderOK(op, f < g, f == g), nil
		}
	}
	if s, ok := valueString(x); ok {
		if t, ok := valueString(y); ok {
			return orderOK(op, s < t, s == t), nil
		}
	}
	return nil, fmt.Errorf("'%s' not supported between these values", op)
}

func orderOK(op string, less, eq bool) bool {
	switch op {
	case "<":
		return less
	case "<=":
		return less || eq
	case ">":
		return !less && !eq
	}
	return !less
}

// evalCondition ports eval_condition: true when condition is set and truthy for doc.
// Evaluation errors count as "not satisfied" (the condition was validated on save).
func evalCondition(doc document.Doc, condition string) bool {
	if condition == "" {
		return false
	}
	n, err := parseCondition(condition)
	if err != nil {
		return false
	}
	v, err := n(doc)
	return err == nil && truthy(v)
}
