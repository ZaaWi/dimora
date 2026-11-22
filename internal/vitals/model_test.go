package vitals

import "testing"

func TestFinishDerivesWeightDeltaAndRounds(t *testing.T) {
	start, end, sleep := 82.4, 81.5, 7.3333333
	s := Summary{WeightStartKg: &start, WeightEndKg: &end, AvgSleepHours: &sleep}
	Finish(&s)
	if s.WeightDeltaKg == nil || *s.WeightDeltaKg != -0.9 || *s.AvgSleepHours != 7.33 {
		t.Fatalf("unexpected summary %+v", s)
	}
	empty := Summary{}
	Finish(&empty)
	if empty.WeightDeltaKg != nil {
		t.Error("weight delta without weigh-ins")
	}
}

func TestWorkoutValidation(t *testing.T) {
	ok := WorkoutInput{WorkoutType: "walk", Title: " Walk ", DurationMin: 20, Intensity: "light"}
	if !ok.validate() || ok.Title != "Walk" || ok.Exercises == nil {
		t.Errorf("rejected a valid workout: %+v", ok)
	}
	bad := WorkoutInput{WorkoutType: "walk", Title: "x", DurationMin: 20, Intensity: "light", Exercises: make([]Exercise, 51)}
	if bad.validate() {
		t.Error("accepted 51 exercises")
	}
}
