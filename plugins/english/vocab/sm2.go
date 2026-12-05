package vocab

import (
	"math"
	"time"
)

const (
	// Quality grades matching the SM-2 scale used in the review UI.
	GradeAgain = 1 // 忘了
	GradeHard  = 3 // 模糊
	GradeGood  = 4 // 认识
	GradeEasy  = 5 // 熟练
)

const (
	DefaultEaseFactor = 2.5
	MinEaseFactor     = 1.3
)

// SM2State stores the spaced-repetition scheduling state for a vocabulary item.
type SM2State struct {
	Repetitions  int       `json:"repetitions"`
	IntervalDays int       `json:"intervalDays"`
	EaseFactor   float64   `json:"easeFactor"`
	NextReviewAt time.Time `json:"nextReviewAt"`
	LastReviewAt time.Time `json:"lastReviewAt,omitempty"`
	ReviewCount  int       `json:"reviewCount"`
	LapseCount   int       `json:"lapseCount"`
}

// NewSM2State creates the initial state for a newly saved word, due immediately for first review.
func NewSM2State(now time.Time) SM2State {
	return SM2State{
		Repetitions:  0,
		IntervalDays: 0,
		EaseFactor:   DefaultEaseFactor,
		NextReviewAt: now,
	}
}

// ReviewSM2 applies one SM-2 review step with quality q in [0, 5].
func ReviewSM2(state SM2State, quality int, now time.Time) SM2State {
	if quality < 0 {
		quality = 0
	}
	if quality > 5 {
		quality = 5
	}

	ef := state.EaseFactor
	if ef < MinEaseFactor {
		ef = DefaultEaseFactor
	}

	// Standard SM-2 ease factor update.
	qDiff := float64(5 - quality)
	ef = ef + (0.1 - qDiff*(0.08+qDiff*0.02))
	if ef < MinEaseFactor {
		ef = MinEaseFactor
	}
	ef = math.Round(ef*100) / 100

	next := state
	next.EaseFactor = ef
	next.LastReviewAt = now
	next.ReviewCount++

	if quality < 3 {
		next.Repetitions = 0
		next.IntervalDays = 1
		next.LapseCount++
		next.NextReviewAt = now.Add(24 * time.Hour)
		return next
	}

	switch next.Repetitions {
	case 0:
		next.IntervalDays = 1
	case 1:
		if quality == GradeHard {
			next.IntervalDays = 3
		} else {
			next.IntervalDays = 6
		}
	default:
		prev := next.IntervalDays
		if prev < 1 {
			prev = 1
		}
		if quality == GradeHard {
			interval := int(math.Round(float64(prev) * 1.2))
			if interval < prev+1 {
				interval = prev + 1
			}
			next.IntervalDays = interval
		} else {
			interval := int(math.Round(float64(prev) * ef))
			if interval < prev+1 {
				interval = prev + 1
			}
			next.IntervalDays = interval
		}
	}

	next.Repetitions++
	next.NextReviewAt = now.Add(time.Duration(next.IntervalDays) * 24 * time.Hour)
	return next
}

// IsDue reports whether the item is ready for review at time now.
func (s SM2State) IsDue(now time.Time) bool {
	if s.NextReviewAt.IsZero() {
		return true
	}
	return !s.NextReviewAt.After(now)
}
