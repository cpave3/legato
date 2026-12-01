package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestPluginValuesAreKeptForATaskUpToALimitAndGoWithIt(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	if err := s.CreateTask(ctx, Task{ID: "t1", Title: "T", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	put := func(key, value string) error {
		_, err := s.PutPluginValue(ctx, "report", "t1", key, value, 2, 10)
		return err
	}
	if err := put("a", `"12345"`); err != nil {
		t.Fatal(err)
	}
	// A value replaces its own size, and the whole counts in bytes.
	if err := put("a", `"1234567"`); err != nil {
		t.Errorf("replacing a value: %v", err)
	}
	if err := put("b", `12`); !errors.Is(err, ErrPluginStoreFull) {
		t.Errorf("past the bytes: %v", err)
	}
	if err := put("a", `"é"`); err != nil {
		t.Fatal(err)
	}
	if err := put("b", `1`); err != nil {
		t.Fatal(err)
	}
	if err := put("c", `1`); !errors.Is(err, ErrPluginStoreFull) {
		t.Errorf("past the keys: %v", err)
	}
	if got, err := s.PluginValue(ctx, "report", "t1", "a"); err != nil || got.Value != `"é"` || got.UpdatedAt == "" {
		t.Errorf("%+v, %v", got, err)
	}
	if _, err := s.PluginValue(ctx, "other", "t1", "a"); !errors.Is(err, ErrNotFound) {
		t.Errorf("another plugin's: %v", err)
	}
	list, err := s.PluginValues(ctx, "report", "t1")
	if err != nil || len(list) != 2 || list[0].Key != "a" || strings.Contains(list[0].Value, "é") {
		t.Errorf("%+v, %v", list, err)
	}
	if err := s.DeleteTask(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if list, err := s.PluginValues(ctx, "report", "t1"); err != nil || len(list) != 0 {
		t.Errorf("after the task: %+v, %v", list, err)
	}
}

func TestPluginStates(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	for _, on := range []bool{false, true, false} {
		if err := s.SetPluginEnabled(ctx, "report", on); err != nil {
			t.Fatal(err)
		}
	}
	if states, err := s.PluginStates(ctx); err != nil || len(states) != 1 || states["report"] {
		t.Errorf("%v, %v", states, err)
	}
}
