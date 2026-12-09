package store

import (
	"context"
	"errors"
	"testing"
)

func TestPluginRecordsAreKeptUpToTheirLimitsAndGoWithTheTask(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	for _, id := range []string{"t1", "t2"} {
		if err := s.CreateTask(ctx, Task{ID: id, Title: "T", Status: "Doing"}); err != nil {
			t.Fatal(err)
		}
	}
	limits := PluginRecordLimits{Records: 2, FileBytes: 10}
	record := func(id, task string) PluginRecord {
		return PluginRecord{ID: id, Plugin: "report", TaskID: task, Tool: "submit", Input: `{"a":1}`, AgentID: task, Head: "abc", Truncated: "[]"}
	}
	file := func(id, record string, size int64) PluginFile {
		return PluginFile{ID: id, RecordID: record, Name: "a.png", Size: size, MediaType: "image/png", SHA256: "x"}
	}
	if err := s.AddPluginRecord(ctx, record("r1", "t1"), []PluginFile{file("f1", "r1", 6)}, limits); err != nil {
		t.Fatal(err)
	}
	if err := s.AddPluginRecord(ctx, record("r2", "t1"), []PluginFile{file("f2", "r2", 5)}, limits); !errors.Is(err, ErrPluginStoreFull) {
		t.Errorf("past the file bytes: %v", err)
	}
	if _, err := s.PluginRecord(ctx, "report", "t1", "r2"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a refused record was kept: %v", err)
	}
	if err := s.AddPluginRecord(ctx, record("r2", "t1"), nil, limits); err != nil {
		t.Fatal(err)
	}
	if err := s.AddPluginRecord(ctx, record("r3", "t1"), nil, limits); !errors.Is(err, ErrPluginStoreFull) {
		t.Errorf("past the records: %v", err)
	}
	if err := s.AddPluginRecord(ctx, record("r4", "t2"), nil, limits); err != nil {
		t.Errorf("another task's: %v", err)
	}
	list, err := s.PluginRecords(ctx, "report", "t1", "", 10)
	if err != nil || len(list) != 2 || list[0].ID != "r2" || list[1].ID != "r1" || len(list[1].Files) != 1 || list[1].Files[0].ID != "f1" || list[0].CreatedAt == "" {
		t.Fatalf("%+v, %v", list, err)
	}
	if since, err := s.PluginRecords(ctx, "report", "t1", "r1", 10); err != nil || len(since) != 1 || since[0].ID != "r2" {
		t.Errorf("since: %+v, %v", since, err)
	}
	if _, err := s.PluginRecords(ctx, "report", "t1", "r4", 10); !errors.Is(err, ErrNotFound) {
		t.Errorf("since another task's record: %v", err)
	}
	if counts, err := s.PluginRecordCounts(ctx, "report", "t1"); err != nil || counts["submit"] != 2 {
		t.Errorf("counts %v, %v", counts, err)
	}
	if f, err := s.PluginFile(ctx, "report", "t1", "f1"); err != nil || f.Size != 6 || f.RecordID != "r1" {
		t.Errorf("file %+v, %v", f, err)
	}
	if _, err := s.PluginFile(ctx, "other", "t1", "f1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("another plugin's file: %v", err)
	}
	if err := s.DeleteTask(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if ids, err := s.PluginFileIDs(ctx); err != nil || len(ids) != 0 {
		t.Errorf("files after the task went: %v, %v", ids, err)
	}
	if list, err := s.PluginRecords(ctx, "report", "t2", "", 10); err != nil || len(list) != 1 {
		t.Errorf("t2's: %v, %v", list, err)
	}
}
