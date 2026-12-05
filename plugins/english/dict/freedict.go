package dict

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const defaultFreeDictBaseURL = "https://api.dictionaryapi.dev/api/v2/entries/en"

// FreeDictEntry contains enriched English-English definitions, examples, and audio URL.
type FreeDictEntry struct {
	Word        string          `json:"word"`
	PhoneticUK  string          `json:"phoneticUk,omitempty"`
	PhoneticUS  string          `json:"phoneticUs,omitempty"`
	AudioURL    string          `json:"audioUrl,omitempty"`
	AudioURLUS  string          `json:"audioUrlUs,omitempty"`
	AudioURLUK  string          `json:"audioUrlUk,omitempty"`
	Definitions []POSDefinition `json:"definitions,omitempty"`
	Examples    []string        `json:"examples,omitempty"`
	FetchedAt   time.Time       `json:"fetchedAt,omitempty"`
}

// FreeDictClient queries the keyless Free Dictionary API (api.dictionaryapi.dev).
type FreeDictClient struct {
	BaseURL string
	Client  *http.Client
}

// NewFreeDictClient constructs a FreeDictClient with sensible timeouts.
func NewFreeDictClient() *FreeDictClient {
	return &FreeDictClient{
		BaseURL: defaultFreeDictBaseURL,
		Client: &http.Client{
			Timeout: 8 * time.Second,
		},
	}
}

type freeDictAPIEntry struct {
	Word      string `json:"word"`
	Phonetic  string `json:"phonetic"`
	Phonetics []struct {
		Text  string `json:"text"`
		Audio string `json:"audio"`
	} `json:"phonetics"`
	Meanings []struct {
		PartOfSpeech string `json:"partOfSpeech"`
		Definitions  []struct {
			Definition string `json:"definition"`
			Example    string `json:"example"`
		} `json:"definitions"`
	} `json:"meanings"`
}

// Lookup fetches English definitions, example sentences, IPA phonetics, and MP3 pronunciation URL.
func (c *FreeDictClient) Lookup(ctx context.Context, word string) (*FreeDictEntry, error) {
	w := strings.ToLower(strings.TrimSpace(word))
	if w == "" {
		return nil, errors.New("查询单词不能为空")
	}

	baseURL := c.BaseURL
	if baseURL == "" {
		baseURL = defaultFreeDictBaseURL
	}
	client := c.Client
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}

	endpoint := strings.TrimRight(baseURL, "/") + "/" + url.PathEscape(w)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "FluentLauncher-EnglishPlugin/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("Free Dictionary 未收录词条 %q", w)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Free Dictionary 请求失败 (HTTP %d)", resp.StatusCode)
	}

	return ParseFreeDictJSON(w, body)
}

// ParseFreeDictJSON parses the JSON array payload returned by api.dictionaryapi.dev.
func ParseFreeDictJSON(word string, body []byte) (*FreeDictEntry, error) {
	var raw []freeDictAPIEntry
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("解析 Free Dictionary 响应失败: %w", err)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("Free Dictionary 返回空结果")
	}

	entry := &FreeDictEntry{
		Word:      raw[0].Word,
		FetchedAt: time.Now(),
	}
	if entry.Word == "" {
		entry.Word = word
	}

	var fallbackAudio string
	var fallbackPhonetic string
	for _, item := range raw {
		if fallbackPhonetic == "" && strings.TrimSpace(item.Phonetic) != "" {
			fallbackPhonetic = cleanPhonetic(item.Phonetic)
		}
		for _, p := range item.Phonetics {
			text := cleanPhonetic(p.Text)
			audio := strings.TrimSpace(p.Audio)
			lowerAudio := strings.ToLower(audio)
			if strings.Contains(lowerAudio, "-us.") || strings.Contains(lowerAudio, "_us.") {
				if entry.PhoneticUS == "" && text != "" {
					entry.PhoneticUS = text
				}
				if entry.AudioURLUS == "" && audio != "" {
					entry.AudioURLUS = audio
				}
				if entry.AudioURL == "" && audio != "" {
					entry.AudioURL = audio
				}
			} else if strings.Contains(lowerAudio, "-uk.") || strings.Contains(lowerAudio, "_uk.") {
				if entry.PhoneticUK == "" && text != "" {
					entry.PhoneticUK = text
				}
				if entry.AudioURLUK == "" && audio != "" {
					entry.AudioURLUK = audio
				}
				if fallbackAudio == "" && audio != "" {
					fallbackAudio = audio
				}
			} else {
				if fallbackPhonetic == "" && text != "" {
					fallbackPhonetic = text
				}
				if fallbackAudio == "" && audio != "" {
					fallbackAudio = audio
				}
			}
		}
	}
	if entry.AudioURL == "" {
		entry.AudioURL = fallbackAudio
	}
	if entry.PhoneticUS == "" && entry.PhoneticUK == "" {
		entry.PhoneticUS = fallbackPhonetic
	}

	posMap := make(map[string]int)
	seenExamples := make(map[string]bool)
	for _, item := range raw {
		for _, m := range item.Meanings {
			pos := abbreviatePOS(m.PartOfSpeech)
			for _, d := range m.Definitions {
				defText := strings.TrimSpace(d.Definition)
				if defText != "" {
					if idx, ok := posMap[pos]; ok {
						if len(entry.Definitions[idx].Meanings) < 3 {
							entry.Definitions[idx].Meanings = append(entry.Definitions[idx].Meanings, defText)
						}
					} else {
						posMap[pos] = len(entry.Definitions)
						entry.Definitions = append(entry.Definitions, POSDefinition{
							POS:      pos,
							Meanings: []string{defText},
						})
					}
				}
				ex := strings.TrimSpace(d.Example)
				if ex != "" && !seenExamples[ex] && len(entry.Examples) < 5 {
					seenExamples[ex] = true
					entry.Examples = append(entry.Examples, ex)
				}
			}
		}
	}

	return entry, nil
}

func cleanPhonetic(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "/")
	s = strings.TrimSuffix(s, "/")
	return strings.TrimSpace(s)
}

func abbreviatePOS(pos string) string {
	switch strings.ToLower(strings.TrimSpace(pos)) {
	case "noun":
		return "n."
	case "verb":
		return "v."
	case "adjective":
		return "adj."
	case "adverb":
		return "adv."
	case "preposition":
		return "prep."
	case "conjunction":
		return "conj."
	case "pronoun":
		return "pron."
	case "interjection":
		return "int."
	default:
		return strings.TrimSpace(pos)
	}
}
