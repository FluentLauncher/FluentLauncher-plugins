package dict

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFreeDictLookupAndParse(t *testing.T) {
	sample := `[
	  {
	    "word": "implement",
	    "phonetic": "/ˈɪmpləmənt/",
	    "phonetics": [
	      {"text": "/ˈɪmplɪmənt/", "audio": "https://api.dictionaryapi.dev/media/pronunciations/en/implement-uk.mp3"},
	      {"text": "/ˈɪmpləmənt/", "audio": "https://api.dictionaryapi.dev/media/pronunciations/en/implement-us.mp3"}
	    ],
	    "meanings": [
	      {
	        "partOfSpeech": "noun",
	        "definitions": [
	          {"definition": "A tool or instrument for working with.", "example": "Flint implements were found at the site."}
	        ]
	      },
	      {
	        "partOfSpeech": "verb",
	        "definitions": [
	          {"definition": "To bring about; to put into practice.", "example": "We need to implement the new policy immediately."}
	        ]
	      }
	    ]
	  }
	]`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/implement" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(sample))
	}))
	defer srv.Close()

	client := &FreeDictClient{BaseURL: srv.URL, Client: srv.Client()}
	entry, err := client.Lookup(context.Background(), "implement")
	if err != nil {
		t.Fatalf("Lookup failed: %v", err)
	}
	if entry.Word != "implement" {
		t.Fatalf("unexpected word: %q", entry.Word)
	}
	if entry.PhoneticUS != "ˈɪmpləmənt" || entry.PhoneticUK != "ˈɪmplɪmənt" {
		t.Fatalf("unexpected phonetics: US=%q UK=%q", entry.PhoneticUS, entry.PhoneticUK)
	}
	if entry.AudioURL != "https://api.dictionaryapi.dev/media/pronunciations/en/implement-us.mp3" {
		t.Fatalf("expected US audio URL preference, got %q", entry.AudioURL)
	}
	if len(entry.Definitions) != 2 || entry.Definitions[0].POS != "n." || entry.Definitions[1].POS != "v." {
		t.Fatalf("unexpected definitions: %+v", entry.Definitions)
	}
	if len(entry.Examples) != 2 {
		t.Fatalf("expected 2 examples, got %d", len(entry.Examples))
	}

	// Verify 404 handling.
	if _, err := client.Lookup(context.Background(), "notawordxyz"); err == nil {
		t.Fatal("expected error for 404 word")
	}
}
