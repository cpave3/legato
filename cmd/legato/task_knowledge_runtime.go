package main

import (
	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// wireTaskKnowledge makes a task's activity list the knowledge pages it
// wrote (LEG-843), through this process's knowledge service.
func wireTaskKnowledge(cfg *config.Config, db *store.Store, board service.BoardService) {
	if holder, ok := board.(service.TaskKnowledgeHolder); ok {
		holder.SetKnowledge(knowledgeFor(cfg, db))
	}
}
