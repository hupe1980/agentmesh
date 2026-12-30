package main

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/hupe1980/agentmesh/tool"
)

var (
	errCatalog  = errors.New("invalid host catalog")
	errBudget   = errors.New("bundle exceeds request budget")
	errRephrase = errors.New("please describe the task more precisely")
	errChoice   = errors.New("request a new choice")
	tag         = regexp.MustCompile("^[a-z0-9]{1,32}$")
	id          = regexp.MustCompile("^[a-z]{1,32}$")
	words       = regexp.MustCompile("[a-zA-Z0-9]+")
)

type bundle struct {
	ID, Label     string
	Tags, Members []string
}

// The host publishes a fresh immutable catalog when permissions change.
type catalog struct {
	tools  []tool.Tool
	groups []bundle
}

type selection struct {
	Tools []tool.Tool
	Bytes int
	Ask   *question
}

type question struct {
	Labels  []string
	options map[string][]tool.Tool
	catalog *catalog
	expires time.Time
}

// A session belongs to one user. Serialize requests in that session.
// The pending object stays in the host, only labels go to the UI.
type session struct{ pending *question }

func definitionBytes(tools []tool.Tool) (int, error) {
	defs := make([]*tool.Definition, len(tools))
	for i, t := range tools {
		defs[i] = t.Definition()
	}
	encoded, err := json.Marshal(defs)
	return len(encoded), err
}

func admit(tools []tool.Tool) (selection, error) {
	if len(tools) == 0 || len(tools) > 5 {
		return selection{}, errBudget
	}
	n, err := definitionBytes(tools)
	if err != nil || n > 8192 {
		return selection{}, errBudget
	}
	return selection{Tools: tools, Bytes: n}, nil
}

func (s *session) answer(c *catalog, q *question, label string, now time.Time) (selection, error) {
	pending := s.pending
	s.pending = nil
	if q == nil || pending != q || q.catalog != c || !now.Before(q.expires) || q.options[label] == nil {
		return selection{}, errChoice
	}
	return admit(q.options[label])
}

func (c *catalog) allowed() (map[string]tool.Tool, error) {
	if c == nil || len(c.tools) > 1000 || len(c.groups) > 100 {
		return nil, errCatalog
	}
	out := make(map[string]tool.Tool, len(c.tools))
	for _, t := range c.tools {
		if t == nil || t.Name() == "" || out[t.Name()] != nil {
			return nil, errCatalog
		}
		d := t.Definition()
		if d == nil || d.Function.Name != t.Name() {
			return nil, errCatalog
		}
		if _, ok := t.(tool.InstructionProvider); ok {
			continue
		}
		out[t.Name()] = t
	}
	return out, nil
}

func (b bundle) resolve(allowed map[string]tool.Tool) ([]tool.Tool, error) {
	if !id.MatchString(b.ID) || !publicLabel(b.Label) || !unique(b.Members) || !unique(b.Tags) {
		return nil, errCatalog
	}
	for _, t := range b.Tags {
		if !tag.MatchString(t) {
			return nil, errCatalog
		}
	}
	tools := make([]tool.Tool, len(b.Members))
	for i, name := range b.Members {
		if allowed[name] == nil {
			return nil, nil
		}
		tools[i] = allowed[name]
	}
	return tools, nil
}

func publicLabel(label string) bool {
	return len(label) <= 64 && utf8.ValidString(label) && strings.TrimSpace(label) != "" && strings.IndexFunc(label, unicode.IsControl) < 0
}

func unique(values []string) bool {
	if len(values) == 0 || len(values) > 16 {
		return false
	}
	seen := map[string]bool{}
	for _, v := range values {
		if v == "" || seen[v] {
			return false
		}
		seen[v] = true
	}
	return true
}

func (s *session) start(c *catalog, text string, now time.Time) (selection, error) {
	s.pending = nil
	if len(text) > 512 || !utf8.ValidString(text) {
		return selection{}, errRephrase
	}
	allowed, err := c.allowed()
	if err != nil {
		return selection{}, err
	}
	tokens := map[string]bool{}
	for _, word := range words.FindAllString(text, -1) {
		tokens[strings.ToLower(word)] = true
	}
	q := &question{catalog: c, expires: now.Add(time.Minute), options: map[string][]tool.Tool{}}
	best := 0
	ids, labels := map[string]bool{}, map[string]bool{}
	for _, b := range c.groups {
		if ids[b.ID] || labels[b.Label] {
			return selection{}, errCatalog
		}
		ids[b.ID], labels[b.Label] = true, true
		tools, err := b.resolve(allowed)
		if err != nil {
			return selection{}, err
		}
		if tools == nil {
			continue
		}
		score := 0
		for _, word := range b.Tags {
			if tokens[word] {
				score++
			}
		}
		if score < best || score == 0 {
			continue
		}
		if score > best {
			q.Labels = nil
			clear(q.options)
			best = score
		}
		q.Labels = append(q.Labels, b.Label)
		q.options[b.Label] = tools
	}
	if len(q.Labels) == 0 || len(q.Labels) > 5 {
		return selection{}, errRephrase
	}
	if len(q.Labels) == 1 {
		return admit(q.options[q.Labels[0]])
	}
	s.pending = q
	return selection{Ask: q}, nil
}
