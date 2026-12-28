package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
)

func columnCSV(ids []int) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.Itoa(id)
	}
	return strings.Join(parts, ",")
}
func (b *Board) effectiveOrder() []int { return b.columnOrder(false) }
func (b *Board) columnOrder(includeArchived bool) []int {
	eligible := func(id int) bool {
		return id >= 0 && id < len(b.columns) && b.columns[id] != "" && (includeArchived || b.columnActive(id))
	}
	last := -1
	for id := range b.columns {
		if eligible(id) {
			last = id
		}
	}
	if eligible(doneID) {
		last = doneID
	}
	seen := make(map[int]bool)
	var out []int
	add := func(id int) {
		if eligible(id) && id != last && !seen[id] {
			out = append(out, id)
			seen[id] = true
		}
	}
	for _, id := range b.orderPreference {
		add(id)
	}
	for id := range b.columns {
		add(id)
	}
	if last >= 0 {
		out = append(out, last)
	}
	return out
}
func (b *Board) loadOrder() error {
	raw, err := readDocument(b.path + ".column-order.json")
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var fields []json.RawMessage
	bad := errors.New("invalid saved column order")
	if json.Unmarshal(raw, &fields) != nil || len(fields) == 0 {
		return bad
	}
	seen := map[int]bool{}
	ids := make([]int, 0, len(fields))
	for _, v := range fields {
		s := string(v)
		id, err := strconv.Atoi(s)
		if err != nil || id < 0 || id >= len(b.columns) || strconv.Itoa(id) != s || seen[id] {
			return bad
		}
		seen[id] = true
		ids = append(ids, id)
	}
	b.orderPreference = ids
	return nil
}
func (b *Board) changeOrder(w http.ResponseWriter, r *http.Request) {
	if !parseProjectForm(w, r) {
		return
	}
	if len(r.PostForm) != 2 || len(r.PostForm["previous"]) != 1 || len(r.PostForm["order"]) != 1 {
		uiError(w, r, "Ошибка формы", 400)
		return
	}
	current := b.effectiveOrder()
	parse := func(s string) ([]int, bool) {
		var out []int
		seen := map[int]bool{}
		for _, p := range strings.Split(s, ",") {
			n, e := strconv.Atoi(p)
			if e != nil || n < 0 || strconv.Itoa(n) != p || seen[n] {
				return nil, false
			}
			seen[n] = true
			out = append(out, n)
		}
		return out, true
	}
	prev, ok := parse(r.PostForm.Get("previous"))
	if !ok {
		uiError(w, r, "Ошибка формы", 400)
		return
	}
	if columnCSV(prev) != columnCSV(current) {
		uiError(w, r, "Порядок колонок изменился. Обнови доску", 409)
		return
	}
	ids, ok := parse(r.PostForm.Get("order"))
	if !ok || len(ids) != len(current) || len(ids) == 0 || ids[len(ids)-1] != current[len(current)-1] {
		uiError(w, r, "Ошибка формы", 400)
		return
	}
	for _, id := range ids {
		if !b.columnActive(id) {
			uiError(w, r, "Ошибка формы", 400)
			return
		}
	}
	// Only replace active slots. Archived columns keep their relative positions for restore.
	full := b.columnOrder(true)
	next := 0
	for i, id := range full {
		if b.columnActive(id) {
			full[i] = ids[next]
			next++
		}
	}
	if err := save(b.path+".column-order.json", full); err != nil {
		uiError(w, r, "Не удалось сохранить колонки", 500)
		return
	}
	b.orderPreference = full
	http.Redirect(w, r, boardBaseFor(r), 303)
}
