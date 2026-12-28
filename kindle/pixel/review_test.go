package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Two cards can have the same words. The grade belongs to the one with the
// chosen review, and never to one that was removed or graded meanwhile.
func TestAGradeKnowsEqualCardsApart(t *testing.T) {
	one := []string{"S", "Alpha", "A"}
	for _, c := range []struct {
		later map[string]cardReview
		want  string
	}{
		{map[string]cardReview{"7": {Days: 4, Due: 9}, "8": {Days: 2, Due: 5}}, "8"},
		{map[string]cardReview{"7": {Days: 2, Due: cardOver}, "8": {Days: 4, Due: cardOver}}, ""},
		{map[string]cardReview{"7": {Days: 1, Due: 7}, "8": {Days: 4, Due: 9}}, ""},
	} {
		reviews, graded, tries := map[string]cardReview{"7": {Days: 2, Due: 5}, "8": {Days: 4, Due: 9}}, "", 0
		x := answering(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "GET" {
				json.NewEncoder(w).Encode(map[string]any{"revision": "1", "state": seed(map[string]any{"extra": [][]string{one, one}, "reviews": reviews})})
				return
			}
			if tries++; tries == 1 {
				reviews = c.later
				w.WriteHeader(409)
				return
			}
			var ops []struct{ Name string }
			json.NewDecoder(r.Body).Decode(&ops)
			graded = ops[0].Name
			io.WriteString(w, `{"revision":"2"}`)
		})
		if _, err := cmdCardReview(x, []string{"1", "good"}, nil); graded != c.want || (err == nil) != (c.want != "") {
			t.Error(c.later, graded, err)
		}
	}
}

// answering is a client of a stand-in helper.
func answering(t *testing.T, answer http.HandlerFunc) *tool {
	t.Helper()
	server := httptest.NewServer(answer)
	t.Cleanup(server.Close)
	c := newClient(filepath.Join(t.TempDir(), "none"))
	c.http = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		r.URL.Scheme, r.URL.Host = "http", strings.TrimPrefix(server.URL, "http://")
		return http.DefaultTransport.RoundTrip(r)
	})}
	return &tool{client: c, now: time.Now, out: io.Discard, in: strings.NewReader("")}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A sync can move a card between the read and the save. The grade is for the
// card, not for its number.
func TestAGradeFollowsItsCard(t *testing.T) {
	for _, c := range []struct {
		later [][]string
		want  string
	}{
		{[][]string{{"S", "Beta", "B"}, {"S", "Alpha", "A"}}, "8"},
		{[][]string{{"S", "Beta", "B"}}, ""},
		{[][]string{{"S", "Beta", "B"}, {"S", "Alpha", "A"}, {"S", "Alpha", "A"}}, "8"}, // alike in every way
	} {
		cards, graded := [][]string{{"S", "Alpha", "A"}}, ""
		x := answering(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "GET" {
				json.NewEncoder(w).Encode(map[string]any{"revision": "1", "state": seed(map[string]any{"extra": cards})})
				return
			}
			if len(cards) == 1 && cards[0][1] == "Alpha" {
				cards = c.later
				w.WriteHeader(409)
				return
			}
			var ops []struct{ Name string }
			json.NewDecoder(r.Body).Decode(&ops)
			graded = ops[0].Name
			io.WriteString(w, `{"revision":"2"}`)
		})
		if _, err := cmdCardReview(x, []string{"1", "good"}, nil); graded != c.want || (err == nil) != (c.want != "") {
			t.Error(c.later, graded, err)
		}
	}
}

func TestAppendingToAnArchivedNoteKeepsIt(t *testing.T) {
	saved := ""
	x := answering(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/archive/2020" {
			io.WriteString(w, `{"journal":{"2020-03-04":"first"},"history":{}}`)
		} else if r.Method == "GET" {
			json.NewEncoder(w).Encode(map[string]any{"revision": "1", "state": seed(map[string]any{"archived": "2020-12-31"})})
		} else {
			var ops []struct{ Value string }
			json.NewDecoder(r.Body).Decode(&ops)
			saved = ops[0].Value
			io.WriteString(w, `{"revision":"2"}`)
		}
	})
	if _, err := cmdNoteSet(x, []string{"second"}, map[string]string{"date": "2020-03-04", "append": ""}); err != nil || saved != "first\nsecond" {
		t.Fatal(saved, err)
	}
}

func TestJSONTellsOfMissingPictures(t *testing.T) {
	x := answering(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"Digest":"`+strings.Repeat("a", 64)+`","Day":"2019-02-03","MissingPictures":1}`)
	})
	a, err := cmdBackup(x, []string{filepath.Join(t.TempDir(), "a.json")}, nil)
	if err != nil || a.data["missingPictures"] != 1 {
		t.Fatal(a, err)
	}
}
