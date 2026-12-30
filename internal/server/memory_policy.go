package server

import "database/sql"

// Selection, unattended extraction and the enhanced handoff are independent.
// The switches never bypass visibility, stale input or delivery checks.
type memoryPolicy struct {
	Read         bool  `json:"read"`
	Extract      bool  `json:"extract"`
	Brief        bool  `json:"brief"`
	Revision     int64 `json:"revision"`
	generation   int64
	extractSince int64
}

func loadMemoryPolicy(q querier, agent string) (memoryPolicy, error) {
	var p memoryPolicy
	err := q.QueryRow("SELECT read_enabled,extract_enabled,brief_enabled,revision,generation,extract_since FROM memory_policies WHERE agent_id=?", agent).Scan(&p.Read, &p.Extract, &p.Brief, &p.Revision, &p.generation, &p.extractSince)
	if err == sql.ErrNoRows {
		return memoryPolicy{Read: true, Brief: true}, nil
	}
	return p, err
}

func (s *Server) patchMemoryPolicy(c *ctx) (any, error) {
	var in struct {
		Read, Extract, Brief *bool
		Revision             *int64
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	agent := c.r.PathValue("id")
	var p memoryPolicy
	err := s.tx(func(tx *sql.Tx, _ *[]func()) error {
		if err := s.ownAgent(tx, c.a, agent); err != nil {
			return err
		}
		var err error
		p, err = loadMemoryPolicy(tx, agent)
		if err != nil {
			return err
		}
		if in.Revision == nil || *in.Revision != p.Revision {
			return changedMemory()
		}
		if in.Read != nil {
			p.Read = *in.Read
		}
		if in.Extract != nil {
			if !p.Extract && *in.Extract {
				p.extractSince = now()
			}
			p.Extract = *in.Extract
		}
		if in.Brief != nil {
			p.Brief = *in.Brief
		}
		p.Revision++
		_, err = tx.Exec(`INSERT INTO memory_policies(agent_id,read_enabled,extract_enabled,brief_enabled,revision,generation,extract_since)
		 VALUES(?,?,?,?,?,1,?) ON CONFLICT(agent_id) DO UPDATE SET read_enabled=excluded.read_enabled,
         extract_enabled=excluded.extract_enabled,brief_enabled=excluded.brief_enabled,revision=excluded.revision,generation=generation+1,extract_since=excluded.extract_since`,
			agent, p.Read, p.Extract, p.Brief, p.Revision, p.extractSince)
		return err
	})
	return obj{"policy": p}, err
}

func changedMemory() error {
	return errf(409, "memory_changed", "这条记忆已变更或来源不可用，请刷新后再试。")
}

// Invalidate pending agent-side writes after a human correction. A refreshed
// run token references the original generation pinned at first pickup.
func invalidateMemoryWrites(tx *sql.Tx, agent string) error {
	_, err := tx.Exec(`INSERT INTO memory_policies(agent_id,generation) VALUES(?,1)
      ON CONFLICT(agent_id) DO UPDATE SET generation=generation+1`, agent)
	return err
}

func canUseMemory(q querier, a *actor, write bool) (bool, error) {
	p, err := loadMemoryPolicy(q, a.ID)
	if err != nil || !write && !p.Read {
		return false, err
	}
	if a.TokenKind != "run" || a.ExecutionID == "" {
		return true, nil
	}
	var generation int64
	var external bool
	err = q.QueryRow(`SELECT memory_generation,external_context FROM run_directions
        WHERE agent_id=? AND execution_id=? AND group_id=?`, a.ID, a.ExecutionID, a.RunLabel).Scan(&generation, &external)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil || external {
		return false, err
	}
	if write && generation != p.generation {
		return false, changedMemory()
	}
	return true, nil
}
