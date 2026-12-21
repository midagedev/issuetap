// Package jql evaluates the JQL subset gadak and typical clients send.
//
// Supported:
//
//	project = KEY | project in (A, B)
//	key = KEY | key in (...)
//	updated/created >= / > / <= / < timestamp
//	status / statusCategory / issuetype / type / priority / assignee / reporter
//	fixVersion / component (typed arrays on the issue)
//	sprint = / != / in / not in / is [not] EMPTY, with openSprints(),
//	  futureSprints(), closedSprints() as values (gadak GDK-1666)
//	AND / OR / parentheses
//	ORDER BY updated|created|key ASC|DESC
//
// An empty query or a bare ORDER BY matches every issue. Unparseable JQL
// is an error — returning every row would look like a working search.
// A clause or ORDER BY naming a field outside the supported set is an
// error too, the CQL pattern: an unknown field used to evaluate to nil,
// so `=` silently matched nothing and `!=` matched everything, and an
// unknown sort field silently fell back to key order (gadak GDK-1209).
package jql

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/midagedev/issuetap/internal/model"
)

// Query is a parsed JQL.
type Query struct {
	Root  node
	Order []Order
	Raw   string
}

// Order is one ORDER BY term.
type Order struct {
	Field string
	Desc  bool
}

type node interface {
	match(ctx evalCtx, iss *model.Issue) bool
}

type evalCtx struct {
	projectOf        func(string) string
	statusOf         func(*model.Issue) (id, name, cat string)
	typeOf           func(*model.Issue) (id, name string)
	priorityOf       func(*model.Issue) (id, name string)
	userOf           func(id string) *model.User
	sprintNameOf     func(id int64) string
	sprintIDsByState func(state string) []string
	location         *time.Location
}

// Lookup is what the store supplies so JQL can resolve ids to names
// (and the other way) without importing the store package.
type Lookup struct {
	Status           func(id string) *model.Status
	IssueType        func(id string) *model.IssueType
	Priority         func(id string) *model.Priority
	User             func(id string) *model.User
	Sprint           func(id int64) *model.Sprint
	SprintIDsByState func(state string) []string
	Location         *time.Location
}

type cmpOp string

const (
	opEq  cmpOp = "="
	opNeq cmpOp = "!="
	opGT  cmpOp = ">"
	opGTE cmpOp = ">="
	opLT  cmpOp = "<"
	opLTE cmpOp = "<="
	opIn  cmpOp = "in"
	opNin cmpOp = "not in"
)

type pred struct {
	field string
	op    cmpOp
	vals  []string
}

// searchableFields mirrors the pred.values switch — the two must stay in
// lockstep, or a field validates and then evaluates to nothing.
var searchableFields = map[string]bool{
	"project": true, "key": true, "updated": true, "created": true,
	"status": true, "statuscategory": true, "issuetype": true, "type": true,
	"priority": true, "assignee": true, "reporter": true, "summary": true,
	"labels": true, "fixversion": true, "fixversions": true,
	"component": true, "components": true, "sprint": true,
}

const searchableList = "project, key, updated, created, status, statusCategory, issuetype, type, priority, assignee, reporter, summary, labels, fixVersion, component, sprint"

// sortableFields mirrors orderVal.
var sortableFields = map[string]bool{"updated": true, "created": true, "key": true}

type andN struct{ kids []node }
type orN struct{ kids []node }
type notN struct{ kid node }

func (a andN) match(ctx evalCtx, iss *model.Issue) bool {
	for _, k := range a.kids {
		if !k.match(ctx, iss) {
			return false
		}
	}
	return true
}
func (o orN) match(ctx evalCtx, iss *model.Issue) bool {
	for _, k := range o.kids {
		if k.match(ctx, iss) {
			return true
		}
	}
	return false
}
func (n notN) match(ctx evalCtx, iss *model.Issue) bool { return !n.kid.match(ctx, iss) }

func (p pred) match(ctx evalCtx, iss *model.Issue) bool {
	got := p.values(ctx, iss)
	vals := p.expandFns(ctx)
	switch p.op {
	case opIn:
		return anyIn(got, vals)
	case opNin:
		return !anyIn(got, vals)
	case opEq:
		return anyIn(got, vals)
	case opNeq:
		return !anyIn(got, vals)
	case opGT, opGTE, opLT, opLTE:
		if len(vals) == 0 {
			return false
		}
		left, ok1 := parseTime(gotTime(got), ctx.location)
		right, ok2 := parseTime(vals[0], ctx.location)
		if !ok1 || !ok2 {
			return false
		}
		switch p.op {
		case opGT:
			return left.After(right)
		case opGTE:
			return !left.Before(right)
		case opLT:
			return left.Before(right)
		case opLTE:
			return !left.After(right)
		}
	}
	return false
}

// fnValPrefix marks a value lexed as a function call (openSprints() & co).
// Real JQL values cannot contain NUL, so it cannot collide with one.
const fnValPrefix = "\x00fn:"

// sprintFnStates maps the JQL sprint functions to the sprint state they
// ask the store for. openSprints() is active-only — closed sprints are
// closedSprints()'s job.
var sprintFnStates = map[string]string{
	"opensprints":   model.SprintActive,
	"futuresprints": model.SprintFuture,
	"closedsprints": model.SprintClosed,
}

// expandFns replaces function-marked values with the sprint ids they
// resolve to at match time (sprint state is live: a sprint closed after
// parse must leave openSprints()). Plain values pass through untouched.
func (p pred) expandFns(ctx evalCtx) []string {
	out := make([]string, 0, len(p.vals))
	for _, v := range p.vals {
		name := strings.TrimPrefix(v, fnValPrefix)
		if name == v { // no marker
			out = append(out, v)
			continue
		}
		if ctx.sprintIDsByState != nil {
			out = append(out, ctx.sprintIDsByState(sprintFnStates[name])...)
		}
	}
	return out
}

func (p pred) values(ctx evalCtx, iss *model.Issue) []string {
	switch p.field {
	case "project":
		return []string{iss.ProjectKey}
	case "key":
		return []string{iss.Key}
	case "updated":
		return []string{iss.Updated}
	case "created":
		return []string{iss.Created}
	case "status":
		id, name, _ := ctx.statusOf(iss)
		return []string{id, name, strings.ToLower(name)}
	case "statuscategory":
		_, _, cat := ctx.statusOf(iss)
		return []string{cat, model.Category(cat)}
	case "issuetype", "type":
		id, name := ctx.typeOf(iss)
		return []string{id, name, strings.ToLower(name)}
	case "priority":
		id, name := ctx.priorityOf(iss)
		return []string{id, name, strings.ToLower(name)}
	case "assignee":
		return userVals(ctx, iss.AssigneeID)
	case "reporter":
		return userVals(ctx, iss.ReporterID)
	case "summary":
		return []string{iss.Summary}
	case "labels":
		return append([]string{}, iss.Labels...)
	case "fixversion", "fixversions":
		return namedVals(iss.FixVersions)
	case "component", "components":
		return namedVals(iss.Components)
	case "sprint":
		// Membership is the current sprint only (SprintIDs tail) — the
		// Cloud simplification, documented in docs/COMPATIBILITY.md. An
		// issue in no sprint carries the empty value so is EMPTY works.
		if n := len(iss.SprintIDs); n > 0 {
			id := iss.SprintIDs[n-1]
			name := ""
			if ctx.sprintNameOf != nil {
				name = ctx.sprintNameOf(id)
			}
			return []string{strconv.FormatInt(id, 10), name, strings.ToLower(name)}
		}
		return []string{""}
	}
	return nil
}

func namedVals(in []model.Named) []string {
	out := make([]string, 0, len(in)*2)
	for _, n := range in {
		if n.ID != "" {
			out = append(out, n.ID)
		}
		if n.Name != "" {
			out = append(out, n.Name, strings.ToLower(n.Name))
		}
	}
	return out
}

func userVals(ctx evalCtx, id string) []string {
	if id == "" {
		return []string{"", "unassigned", "null"}
	}
	out := []string{id}
	if u := ctx.userOf(id); u != nil {
		out = append(out, u.DisplayName, u.Email, u.Name, u.Key, u.AccountID)
	}
	return out
}

func anyIn(got, want []string) bool {
	for _, g := range got {
		for _, w := range want {
			if g == w || (g != "" && w != "" && strings.EqualFold(g, w)) {
				return true
			}
		}
	}
	return false
}

func gotTime(got []string) string {
	if len(got) == 0 {
		return ""
	}
	return got[0]
}

func parseTime(s string, loc *time.Location) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	if loc == nil {
		loc = time.FixedZone("KST", 9*3600)
	}
	layouts := []string{
		model.JiraTime,
		time.RFC3339,
		time.RFC3339Nano,
		"2006-01-02T15:04:05.000Z",
		"2006/01/02 15:04",
		"2006/01/02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02 15:04:05",
		"2006-01-02",
		"2006/01/02",
	}
	for _, l := range layouts {
		if t, err := time.ParseInLocation(l, s, loc); err == nil {
			return t, true
		}
		if t, err := time.Parse(l, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// Parse compiles JQL. An empty string is a match-all query.
func Parse(raw string) (Query, error) {
	raw = strings.TrimSpace(raw)
	q := Query{Raw: raw}
	if raw == "" {
		return q, nil
	}
	p := &parser{toks: lex(raw)}
	// Split ORDER BY off the end.
	body, order, err := p.splitOrder()
	if err != nil {
		return q, err
	}
	q.Order = order
	if strings.TrimSpace(body) == "" {
		return q, nil
	}
	p2 := &parser{toks: lex(body)}
	n, err := p2.parseOr()
	if err != nil {
		return q, err
	}
	if !p2.done() {
		return q, fmt.Errorf("jql: unexpected token %q", p2.peek().val)
	}
	q.Root = n
	return q, nil
}

// Filter returns the matching issues, already ordered. max < 0 means no cap.
func Filter(issues []*model.Issue, q Query, look Lookup, offset, max int) []*model.Issue {
	ctx := makeCtx(look)
	out := make([]*model.Issue, 0, len(issues))
	for _, iss := range issues {
		if q.Root == nil || q.Root.match(ctx, iss) {
			out = append(out, iss)
		}
	}
	sortIssues(out, q.Order)
	if offset < 0 {
		offset = 0
	}
	if offset > len(out) {
		return nil
	}
	out = out[offset:]
	if max >= 0 && max < len(out) {
		out = out[:max]
	}
	return out
}

// Count is Filter without paging.
func Count(issues []*model.Issue, q Query, look Lookup) int {
	return len(Filter(issues, q, look, 0, -1))
}

func makeCtx(look Lookup) evalCtx {
	loc := look.Location
	if loc == nil {
		loc = time.FixedZone("KST", 9*3600)
	}
	return evalCtx{
		location: loc,
		statusOf: func(iss *model.Issue) (string, string, string) {
			if look.Status != nil {
				if s := look.Status(iss.StatusID); s != nil {
					return s.ID, s.Name, s.StatusCategory.Key
				}
			}
			return iss.StatusID, iss.StatusID, "new"
		},
		typeOf: func(iss *model.Issue) (string, string) {
			if look.IssueType != nil {
				if t := look.IssueType(iss.IssueTypeID); t != nil {
					return t.ID, t.Name
				}
			}
			return iss.IssueTypeID, iss.IssueTypeID
		},
		priorityOf: func(iss *model.Issue) (string, string) {
			if look.Priority != nil {
				if p := look.Priority(iss.PriorityID); p != nil {
					return p.ID, p.Name
				}
			}
			return iss.PriorityID, iss.PriorityID
		},
		userOf: func(id string) *model.User {
			if look.User != nil {
				return look.User(id)
			}
			return nil
		},
		sprintNameOf: func(id int64) string {
			if look.Sprint != nil {
				if sp := look.Sprint(id); sp != nil {
					return sp.Name
				}
			}
			return ""
		},
		sprintIDsByState: look.SprintIDsByState,
	}
}

func sortIssues(issues []*model.Issue, order []Order) {
	if len(order) == 0 {
		// Default: updated desc, then key asc — Cloud's usual.
		order = []Order{{Field: "updated", Desc: true}, {Field: "key", Desc: false}}
	}
	// Each issue's order values are computed once, then sorted on. The
	// comparator used to derive them per comparison — two timestamp parses
	// each — under an insertion sort, which was written when a store was a
	// test fixture of a few dozen issues. At 10,000 issues one page of
	// search spent 0.3s here (gadak GDK-2095). The order is total (the key
	// breaks every tie), so the result does not depend on the algorithm.
	type keyed struct {
		iss  *model.Issue
		vals []string
	}
	rows := make([]keyed, len(issues))
	for i, iss := range issues {
		vals := make([]string, len(order))
		for k, o := range order {
			vals[k] = orderVal(iss, o.Field)
		}
		rows[i] = keyed{iss: iss, vals: vals}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		for k, o := range order {
			if a.vals[k] == b.vals[k] {
				continue
			}
			if o.Desc {
				return a.vals[k] > b.vals[k]
			}
			return a.vals[k] < b.vals[k]
		}
		return a.iss.Key < b.iss.Key
	})
	for i := range rows {
		issues[i] = rows[i].iss
	}
}

func orderVal(iss *model.Issue, field string) string {
	switch strings.ToLower(field) {
	case "updated":
		if t, ok := parseTime(iss.Updated, nil); ok {
			return t.UTC().Format(time.RFC3339Nano)
		}
		return iss.Updated
	case "created":
		if t, ok := parseTime(iss.Created, nil); ok {
			return t.UTC().Format(time.RFC3339Nano)
		}
		return iss.Created
	case "key":
		return iss.Key
	}
	return iss.Key
}

// --- lexer / parser ----------------------------------------------------------

type kind int

const (
	kEOF kind = iota
	kIdent
	kString
	kOp
	kLParen
	kRParen
	kComma
)

type token struct {
	kind kind
	val  string
}

func lex(s string) []token {
	var out []token
	i := 0
	for i < len(s) {
		r, w := utf8.DecodeRuneInString(s[i:])
		if unicode.IsSpace(r) {
			i += w
			continue
		}
		switch r {
		case '(':
			out = append(out, token{kLParen, "("})
			i++
		case ')':
			out = append(out, token{kRParen, ")"})
			i++
		case ',':
			out = append(out, token{kComma, ","})
			i++
		case '"', '\'':
			str, n, ok := readString(s[i:])
			if !ok {
				out = append(out, token{kIdent, s[i:]})
				i = len(s)
				break
			}
			out = append(out, token{kString, str})
			i += n
		case '=', '!', '>', '<':
			op, n := readOp(s[i:])
			out = append(out, token{kOp, op})
			i += n
		default:
			j := i
			for j < len(s) {
				rj, wj := utf8.DecodeRuneInString(s[j:])
				if unicode.IsSpace(rj) || strings.ContainsRune("(),=!<>'\"", rj) {
					break
				}
				j += wj
			}
			out = append(out, token{kIdent, s[i:j]})
			i = j
		}
	}
	out = append(out, token{kEOF, ""})
	return out
}

func readString(s string) (string, int, bool) {
	if s == "" {
		return "", 0, false
	}
	q := s[0]
	if q != '"' && q != '\'' {
		return "", 0, false
	}
	var b strings.Builder
	i := 1
	for i < len(s) {
		if s[i] == '\\' && i+1 < len(s) {
			b.WriteByte(s[i+1])
			i += 2
			continue
		}
		if s[i] == q {
			return b.String(), i + 1, true
		}
		b.WriteByte(s[i])
		i++
	}
	return "", 0, false
}

func readOp(s string) (string, int) {
	if len(s) >= 2 {
		switch s[:2] {
		case "!=", ">=", "<=":
			return s[:2], 2
		}
	}
	return s[:1], 1
}

type parser struct {
	toks []token
	i    int
}

func (p *parser) peek() token {
	if p.i >= len(p.toks) {
		return token{kEOF, ""}
	}
	return p.toks[p.i]
}
func (p *parser) next() token {
	t := p.peek()
	if t.kind != kEOF {
		p.i++
	}
	return t
}
func (p *parser) done() bool { return p.peek().kind == kEOF }

func (p *parser) takeIdent(want string) bool {
	t := p.peek()
	if t.kind == kIdent && strings.EqualFold(t.val, want) {
		p.next()
		return true
	}
	return false
}

func (p *parser) splitOrder() (string, []Order, error) {
	// Reconstruct raw-ish from tokens; find ORDER BY.
	idx := -1
	for i := 0; i < len(p.toks)-1; i++ {
		if p.toks[i].kind == kIdent && strings.EqualFold(p.toks[i].val, "order") &&
			p.toks[i+1].kind == kIdent && strings.EqualFold(p.toks[i+1].val, "by") {
			idx = i
			break
		}
	}
	if idx < 0 {
		return joinToks(p.toks[:len(p.toks)-1]), nil, nil
	}
	body := joinToks(p.toks[:idx])
	rest := p.toks[idx+2:]
	var order []Order
	for len(rest) > 0 && rest[0].kind != kEOF {
		if rest[0].kind != kIdent && rest[0].kind != kString {
			return body, nil, fmt.Errorf("jql: ORDER BY expected field, got %q", rest[0].val)
		}
		field := strings.ToLower(rest[0].val)
		if !sortableFields[field] {
			return body, nil, fmt.Errorf("Not able to sort using field '%s'. Sortable fields: updated, created, key", rest[0].val)
		}
		rest = rest[1:]
		desc := false
		if len(rest) > 0 && rest[0].kind == kIdent {
			switch strings.ToLower(rest[0].val) {
			case "desc":
				desc = true
				rest = rest[1:]
			case "asc":
				rest = rest[1:]
			}
		}
		order = append(order, Order{Field: field, Desc: desc})
		if len(rest) > 0 && rest[0].kind == kComma {
			rest = rest[1:]
		}
	}
	return body, order, nil
}

func joinToks(ts []token) string {
	var b strings.Builder
	for i, t := range ts {
		if t.kind == kEOF {
			continue
		}
		if i > 0 {
			b.WriteByte(' ')
		}
		if t.kind == kString {
			b.WriteByte('"')
			b.WriteString(t.val)
			b.WriteByte('"')
			continue
		}
		b.WriteString(t.val)
	}
	return b.String()
}

func (p *parser) parseOr() (node, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.takeIdent("or") {
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		if o, ok := left.(orN); ok {
			o.kids = append(o.kids, right)
			left = o
		} else {
			left = orN{kids: []node{left, right}}
		}
	}
	return left, nil
}

func (p *parser) parseAnd() (node, error) {
	left, err := p.parseNot()
	if err != nil {
		return nil, err
	}
	for p.takeIdent("and") {
		right, err := p.parseNot()
		if err != nil {
			return nil, err
		}
		if a, ok := left.(andN); ok {
			a.kids = append(a.kids, right)
			left = a
		} else {
			left = andN{kids: []node{left, right}}
		}
	}
	return left, nil
}

func (p *parser) parseNot() (node, error) {
	if p.takeIdent("not") {
		k, err := p.parseNot()
		if err != nil {
			return nil, err
		}
		return notN{kid: k}, nil
	}
	return p.parseAtom()
}

func (p *parser) parseAtom() (node, error) {
	if p.peek().kind == kLParen {
		p.next()
		n, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != kRParen {
			return nil, fmt.Errorf("jql: missing )")
		}
		p.next()
		return n, nil
	}
	return p.parsePred()
}

func (p *parser) parsePred() (node, error) {
	t := p.next()
	if t.kind != kIdent && t.kind != kString {
		return nil, fmt.Errorf("jql: expected field, got %q", t.val)
	}
	field := strings.ToLower(t.val)
	if !searchableFields[field] {
		return nil, fmt.Errorf("Field '%s' does not exist or you do not have permission to view it. Supported fields: %s", t.val, searchableList)
	}
	// not in
	if p.takeIdent("not") {
		if !p.takeIdent("in") {
			return nil, fmt.Errorf("jql: expected IN after NOT")
		}
		vals, err := p.listOrVal()
		if err != nil {
			return nil, err
		}
		if err := fnCheck(field, vals); err != nil {
			return nil, err
		}
		return pred{field: field, op: opNin, vals: vals}, nil
	}
	if p.takeIdent("in") {
		vals, err := p.listOrVal()
		if err != nil {
			return nil, err
		}
		if err := fnCheck(field, vals); err != nil {
			return nil, err
		}
		return pred{field: field, op: opIn, vals: vals}, nil
	}
	// is [not] EMPTY / NULL — Jira's null test, on any searchable field.
	if p.takeIdent("is") {
		neg := p.takeIdent("not")
		t := p.next()
		if t.kind != kIdent || (t.val != "" && !strings.EqualFold(t.val, "empty") && !strings.EqualFold(t.val, "null")) {
			return nil, fmt.Errorf("jql: expected EMPTY or NULL after IS")
		}
		if neg {
			return pred{field: field, op: opNeq, vals: []string{""}}, nil
		}
		return pred{field: field, op: opEq, vals: []string{""}}, nil
	}
	op := p.next()
	var c cmpOp
	switch op.val {
	case "=":
		c = opEq
	case "!=":
		c = opNeq
	case ">":
		c = opGT
	case ">=":
		c = opGTE
	case "<":
		c = opLT
	case "<=":
		c = opLTE
	default:
		return nil, fmt.Errorf("jql: expected operator after %s, got %q", field, op.val)
	}
	val, err := p.value()
	if err != nil {
		return nil, err
	}
	if err := fnCheck(field, []string{val}); err != nil {
		return nil, err
	}
	return pred{field: field, op: c, vals: []string{val}}, nil
}

// fnCheck rejects a sprint function value on any field but sprint. It is
// parsed as a marked value, so elsewhere it could never equal a real value:
// `=` would silently match nothing and `!=` everything.
func fnCheck(field string, vals []string) error {
	if field == "sprint" {
		return nil
	}
	for _, v := range vals {
		if name := strings.TrimPrefix(v, fnValPrefix); name != v {
			return fmt.Errorf("jql: %s() is only valid with the sprint field", name)
		}
	}
	return nil
}

func (p *parser) listOrVal() ([]string, error) {
	if p.peek().kind != kLParen {
		v, err := p.value()
		if err != nil {
			return nil, err
		}
		return []string{v}, nil
	}
	p.next()
	var vals []string
	for {
		if p.peek().kind == kRParen {
			p.next()
			return vals, nil
		}
		v, err := p.value()
		if err != nil {
			return nil, err
		}
		vals = append(vals, v)
		if p.peek().kind == kComma {
			p.next()
			continue
		}
		if p.peek().kind == kRParen {
			p.next()
			return vals, nil
		}
		return nil, fmt.Errorf("jql: expected , or ) in list")
	}
}

func (p *parser) value() (string, error) {
	t := p.next()
	switch t.kind {
	case kString:
		if strings.EqualFold(t.val, "empty") || strings.EqualFold(t.val, "null") {
			return "", nil
		}
		return t.val, nil
	case kIdent:
		if strings.EqualFold(t.val, "empty") || strings.EqualFold(t.val, "null") {
			return "", nil
		}
		// A value function — openSprints() & co. Zero arguments only; the
		// known-name check is here so the error names the call site's word.
		if p.peek().kind == kLParen {
			name := strings.ToLower(t.val)
			if _, ok := sprintFnStates[name]; !ok {
				return "", fmt.Errorf("jql: a function with name '%s' does not exist", t.val)
			}
			p.next()
			if p.peek().kind != kRParen {
				return "", fmt.Errorf("jql: %s() takes no arguments", t.val)
			}
			p.next()
			return fnValPrefix + name, nil
		}
		return t.val, nil
	default:
		// numbers lex as ident; operators shouldn't land here
		if t.val != "" {
			if _, err := strconv.Atoi(t.val); err == nil {
				return t.val, nil
			}
		}
		return "", fmt.Errorf("jql: expected value, got %q", t.val)
	}
}
