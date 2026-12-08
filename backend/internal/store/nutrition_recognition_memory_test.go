package store

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRecognitionMemoryRetention(t *testing.T) {
	r := recognitionTest(t, false, false)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	cutoff := now.AddDate(-1, 0, 0)
	r.exec(t, `INSERT INTO nutrition_recognition_memory
		(user_id,label,language,food_id,quantity,unit,last_chosen_at,created_at)
		VALUES ($1,'old','en',$2,20,'g',$3,$3),($1,'recent','en',$2,20,'g',$4,$3)`,
		r.user, uuid.New(), cutoff, cutoff.Add(time.Second))
	r.exec(t, `INSERT INTO nutrition_recognition_correction_rates (day,label,language,outcome,count)
		VALUES ($1,'old','en','kept',5),($2,'recent','en','kept',5)`,
		now.AddDate(0, 0, -401).Format(time.DateOnly), now.AddDate(0, 0, -400).Format(time.DateOnly))
	_, err := r.st.CleanUpRecognition(t.Context(), now)
	recognitionOK(t, err)
	if count(t, r.db, "SELECT count(*) FROM nutrition_recognition_memory WHERE label='recent'") != 1 ||
		count(t, r.db, "SELECT count(*) FROM nutrition_recognition_memory WHERE label='old'") != 0 ||
		count(t, r.db, "SELECT count(*) FROM nutrition_recognition_correction_rates WHERE label='recent'") != 1 ||
		count(t, r.db, "SELECT count(*) FROM nutrition_recognition_correction_rates WHERE label='old'") != 0 {
		t.Fatal("cleanup failed its retention boundaries")
	}
}
