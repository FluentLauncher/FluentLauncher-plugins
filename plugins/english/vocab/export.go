package vocab

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ExportCSV writes vocabulary items as UTF-8 CSV.
func ExportCSV(w io.Writer, items []Item) error {
	cw := csv.NewWriter(w)
	header := []string{
		"Word",
		"Phonetic",
		"Tags",
		"Translation",
		"FullDefinition",
		"Context",
		"Note",
		"Repetitions",
		"IntervalDays",
		"EaseFactor",
		"NextReviewAt",
	}
	if err := cw.Write(header); err != nil {
		return err
	}
	for _, item := range items {
		nextReview := ""
		if !item.Review.NextReviewAt.IsZero() {
			nextReview = item.Review.NextReviewAt.Format("2006-01-02 15:04:05")
		}
		row := []string{
			item.Word,
			item.Phonetic,
			strings.Join(item.Tags, " "),
			item.Translation,
			item.FullDefinition,
			item.ContextSentence,
			item.Note,
			strconv.Itoa(item.Review.Repetitions),
			strconv.Itoa(item.Review.IntervalDays),
			fmt.Sprintf("%.2f", item.Review.EaseFactor),
			nextReview,
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// ExportAnkiTSV writes vocabulary items in Anki-compatible 3-column TSV (Front, Back, Tags).
func ExportAnkiTSV(w io.Writer, items []Item) error {
	for _, item := range items {
		front := item.Word
		if item.Phonetic != "" {
			front += "<br>/" + item.Phonetic + "/"
		}
		if item.ContextSentence != "" {
			front += "<br><i>" + sanitizeAnkiField(item.ContextSentence) + "</i>"
		}

		back := item.FullDefinition
		if back == "" {
			back = item.Translation
		}
		if item.Exchange != "" {
			back += "\n" + item.Exchange
		}
		if item.Note != "" {
			back += "\n笔记：" + item.Note
		}

		tags := make([]string, 0, len(item.Tags)+1)
		tags = append(tags, "FluentLauncher")
		for _, t := range item.Tags {
			if cleaned := strings.TrimSpace(t); cleaned != "" {
				tags = append(tags, strings.ReplaceAll(cleaned, " ", "_"))
			}
		}

		if _, err := fmt.Fprintf(w, "%s\t%s\t%s\n",
			sanitizeAnkiField(front),
			sanitizeAnkiField(back),
			strings.Join(tags, " "),
		); err != nil {
			return err
		}
	}
	return nil
}

func sanitizeAnkiField(s string) string {
	s = strings.ReplaceAll(s, "\t", " ")
	s = strings.ReplaceAll(s, "\r\n", "<br>")
	s = strings.ReplaceAll(s, "\n", "<br>")
	s = strings.ReplaceAll(s, "\r", "")
	return strings.TrimSpace(s)
}

// WriteExportFile atomically writes exported CSV or Anki TSV to targetPath.
func WriteExportFile(targetPath string, format string, items []Item) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "export-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()

	var writeErr error
	switch strings.ToLower(format) {
	case "csv":
		writeErr = ExportCSV(tmp, items)
	case "anki", "tsv":
		writeErr = ExportAnkiTSV(tmp, items)
	default:
		writeErr = fmt.Errorf("不支持的导出格式: %s", format)
	}
	if writeErr != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return writeErr
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return nil
}
