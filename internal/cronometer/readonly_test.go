package cronometer

import (
	"context"
	"errors"
	"testing"
)

func TestIsReadMethod(t *testing.T) {
	for _, m := range []string{"getDayInfo", "getFood", "findMyFoods", "getDrinkingWater", "getUserFastsForRange"} {
		if !IsReadMethod(m) {
			t.Errorf("%s should be a read", m)
		}
	}
	for _, m := range []string{"updateDiary", "removeServing", "editServing", "addExercise", "deleteFast", "copyDay", "clearDay", "setDayComplete", "setUserPreference", "updateMacroTargetTemplate", "editDiaryEntries"} {
		if IsReadMethod(m) {
			t.Errorf("%s must not be a read", m)
		}
	}
}

func TestCallRPCRefusesWritesInReadOnlyMode(t *testing.T) {
	t.Setenv(ReadOnlyEnv, "1")
	if !ReadOnlyMode() {
		t.Fatal("ReadOnlyMode false with env=1")
	}
	// No session and no server: a write must be refused before any I/O.
	c := &Client{}
	_, err := c.CallRPC(context.Background(), NewRPC("removeServing", tString, "J", "I"))
	if !errors.Is(err, ErrReadOnly) {
		t.Fatalf("want ErrReadOnly, got %v", err)
	}
	// Reads pass the guard (and then fail for lack of a session).
	_, err = c.CallRPC(context.Background(), NewRPC("getDayInfo", tString))
	if errors.Is(err, ErrReadOnly) || !errors.Is(err, ErrNoSession) {
		t.Fatalf("read should pass the guard, got %v", err)
	}
	t.Setenv(ReadOnlyEnv, "")
	if ReadOnlyMode() {
		t.Fatal("ReadOnlyMode true with empty env")
	}
}
