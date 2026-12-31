package server

import (
	"database/sql"
	"slices"

	"pichat/internal/i18n"
)

// A child is a separate plan in the accepting manager's workspace. Its
// authority is a live edge to one assignment, never a new grant. The
// manager must still deliver into the parent and pass the parent's review.
const maxSwarmDepth = 6

type swarmParent struct {
	ID      string `json:"id"`
	Group   string `json:"groupId"`
	Step    string `json:"step"`
	Task    string `json:"taskId"`
	Version int64  `json:"version"`
	Depth   int    `json:"depth"`
}

func (r *swarmRun) depth() int {
	if r.Parent != nil {
		return r.Parent.Depth
	}
	return 0
}
func (r *swarmRun) parentStep(q querier) (*swarmRun, *swarmStep, error) {
	p := r.Parent
	if p == nil || p.Depth < 1 || p.Depth > maxSwarmDepth {
		return nil, nil, swarmConflict()
	}
	parent, err := swarmLoad(q, p.ID)
	if err != nil {
		return nil, nil, err
	}
	v := parent.step(p.Step)
	if parent.Group != p.Group || parent.Owner != r.Owner || parent.depth()+1 != p.Depth || v == nil || v.Task != p.Task || v.Worker != r.Lead || v.Child != r.ID {
		return nil, nil, swarmConflict()
	}
	return parent, v, nil
}
func (s *Server) swarmLeader(q querier, r *swarmRun) bool {
	for {
		if !s.swarmLocalLeader(q, r) {
			return false
		}
		if r.Parent == nil {
			return true
		}
		parent, v, err := r.parentStep(q)
		if err != nil || !s.swarmWorker(q, parent, r.Lead) {
			return false
		}
		if r.State != "completed" && r.State != "cancelled" && (parent.State != "running" || v.State != "doing" || v.Version != r.Parent.Version || !parent.inputsValid(q, v)) {
			return false
		}
		r = parent
	}
}
func (r *swarmRun) currentDirection(q querier) bool {
	for {
		if !r.localDirection(q) {
			return false
		}
		if r.Parent == nil {
			return true
		}
		p, _, err := r.parentStep(q)
		if err != nil {
			return false
		}
		r = p
	}
}
func (v *swarmStep) pendingTeam() bool {
	return v.needsTeam() && v.Child == "" && v.Seq == 0 && (v.State == "queued" || v.State == "doing")
}

func teamUnavailable() error {
	return badRequest("此步骤要由主管拆分，请选择有可派直属成员的主管，并检查组织权限和协作层级")
}

func (s *Server) swarmBranch(a *actor, req swarmRequest) (*swarmRun, error) {
	var child *swarmRun
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		var err error
		child, err = s.branchTx(tx, after, a, req)
		return err
	})
	return child, err
}

func (s *Server) branchTx(tx *sql.Tx, after *[]func(), a *actor, req swarmRequest) (*swarmRun, error) {
	var child *swarmRun
	err := func() error {
		parent, err := swarmLoad(tx, req.ID)
		if err != nil {
			return err
		}
		if !s.swarmCanRead(tx, parent, a) {
			return swarmMissing()
		}
		v := parent.step(req.Step)
		if v == nil || v.Task == "" || v.Task != req.TaskID || (v.State != "doing" && !(req.Accept && v.State == "queued")) || v.Seq != 0 || parent.State != "running" || !s.swarmEnabled() || !s.swarmLeader(tx, parent) || !s.swarmWorker(tx, parent, v.Worker) || !parent.currentDirection(tx) || !parent.inputsValid(tx, v) || !swarmNotified(tx, parent, v, v.Worker) {
			return swarmConflict()
		}
		if a.isAgent() && (a.ID != v.Worker || a.RunLabel != parent.Group || !opsCommander(a)) {
			return controlDenied()
		}
		if err := checkDirections(tx, a); err != nil {
			return err
		}
		if v.Child != "" {
			prev, err := swarmLoad(tx, v.Child)
			if err != nil {
				return err
			}
			// Return the existing child only while it is still active/paused for the same version.
			// Once completed or cancelled, allow starting a new iteration round on this step.
			if prev.State != "cancelled" && prev.State != "completed" || prev.Parent == nil || prev.Parent.Version != v.Version {
				child = prev
				return nil
			}
		}
		if req.Revision != parent.Revision || parent.depth() >= maxSwarmDepth {
			return swarmConflict()
		}
		if v.State == "queued" {
			// This is an explicit request from the assigned run. Never infer
			// acceptance from prose, a delivery event or the supervisor's boss.
			if !a.isAgent() || v.Child != "" {
				return controlDenied()
			}
			doing := "doing"
			if _, err := s.updateTaskUsing(a, v.Task, taskPatch{Status: &doing}, func(write func(*sql.Tx, *[]func()) error) error {
				return write(tx, after)
			}); err != nil {
				return err
			}
			// Acceptance advanced the parent, including its revision. Use the
			// new snapshot so that no progress or sibling state is overwritten.
			parent, err = swarmLoad(tx, req.ID)
			if err != nil {
				return err
			}
			v = parent.step(req.Step)
			if v == nil || v.Task != req.TaskID || v.State != "doing" || v.Child != "" || parent.State != "running" {
				return swarmConflict()
			}
		}
		if err := s.allowSwarmChild(tx, parent, v); err != nil {
			return err
		}
		req.Urgent = parent.Urgent
		if req.WorkstreamID == "" {
			req.WorkstreamID = parent.WorkstreamID
		}
		req.Lead = v.Worker
		req.branch = &swarmParent{ID: parent.ID, Group: parent.Group, Step: v.Key, Task: v.Task, Version: v.Version, Depth: parent.depth() + 1}
		child, err = s.swarmPlan(tx, a, req)
		if err != nil {
			return err
		}
		// Don't allow a reporting cycle, even with an imported legacy org.
		for n := parent; ; {
			if n.Lead == child.Lead || child.participant(n.Lead) {
				return controlDenied()
			}
			if n.Parent == nil {
				break
			}
			n, _, err = n.parentStep(tx)
			if err != nil {
				return err
			}
		}
		if v.Child != "" && !slices.Contains(v.Children, v.Child) {
			v.Children = append(v.Children, v.Child)
		}
		v.Child = child.ID
		if !slices.Contains(v.Children, child.ID) {
			v.Children = append(v.Children, child.ID)
		}
		v.resetCheck()
		if err = parent.closeChecks(tx, v); err != nil {
			return err
		}
		if err = parent.event(tx, v, "branch", a.ID, v.Worker, "", 0); err != nil {
			return err
		}
		if err = s.swarmSave(tx, after, parent); err != nil {
			return err
		}
		if err = s.registerSwarm(tx, after, a, child); err != nil {
			return err
		}
		return s.swarmAdvance(tx, after, child)
	}()
	return child, err
}

// Refuse to accumulate concurrent delegated plans on an already running
// local job. Check the real parent card, not just the caller's description.
func (s *Server) allowSwarmChild(tx *sql.Tx, r *swarmRun, v *swarmStep) error {
	var ok bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE id=? AND group_id=? AND assignee_id=? AND status='doing' AND scope_version=? AND freeze_reason='' AND delivery_seq=0)
 AND NOT EXISTS(SELECT 1 FROM jobs WHERE swarm_task=? AND status='running')`, v.Task, r.Group, v.Worker, v.Version, v.Task).Scan(&ok); err != nil {
		return err
	}
	if !ok || swarmHasHelpers(tx, v.Task) {
		return swarmConflict()
	}
	cap := newSwarmCapacity()
	if err := cap.countExits(tx, r.ID, true); err != nil {
		return err
	}
	if cap.draining[v.Key] {
		return swarmConflict()
	}
	return nil
}

func (s *Server) swarmChildFinished(tx *sql.Tx, after *[]func(), r *swarmRun) error {
	p, v, err := r.parentStep(tx)
	if err != nil {
		return err
	}
	if p.State != "running" || v.State != "doing" || v.Version != r.Parent.Version {
		return nil
	}
	v.resetCheck()
	if err = p.closeChecks(tx, v); err != nil {
		return err
	}
	if err = p.event(tx, v, "branch_"+r.State, r.Lead, "", "", 0); err != nil {
		return err
	}
	lang := s.langOf(v.Worker)
	text := i18n.T(lang, "Swarm %s 的子协作已结束，核实子任务结果和跳过项，回到步骤 %s 提交经核验的汇总。", p.ID, v.Key)
	if r.State == "cancelled" {
		text = i18n.T(lang, "Swarm %s 的子协作已取消，步骤 %s 需要重新安排。", p.ID, v.Key)
	}
	if err = s.swarmNotify(tx, after, p, v, "return", v.Worker, text); err != nil {
		return err
	}
	return s.swarmSave(tx, after, p)
}

// Change children in the same transaction as the parent. Never unpause
// a manually paused child, or turn a failed branch into an accepted result.
func (s *Server) cascadeSwarm(tx *sql.Tx, after *[]func(), r *swarmRun, step *swarmStep, action string) error {
	for _, v := range r.Steps {
		if step != nil && step != v || v.Child == "" {
			continue
		}
		c, err := swarmLoad(tx, v.Child)
		if err != nil {
			return err
		}
		if c.State == "completed" || c.State == "cancelled" {
			continue
		}
		switch action {
		case "pause":
			if c.State != "running" {
				continue
			}
			c.State = "paused"
			c.HeldByParent = true
			if err = c.retire(tx, ""); err != nil {
				return err
			}
		case "resume":
			if !c.HeldByParent || c.State != "paused" {
				continue
			}
			if !s.swarmLeader(tx, c) {
				continue
			}
			c.State = "running"
			c.HeldByParent = false
			for _, x := range c.Steps {
				if x.active() != "" && !x.liveChild(tx) {
					if err = s.swarmReissue(tx, after, c, x); err != nil {
						return err
					}
				}
			}
		case "cancel":
			c.State = "cancelled"
			c.HeldByParent = false
			if err = c.retire(tx, ""); err != nil {
				return err
			}
			for _, x := range c.Steps {
				if x.State == "done" || x.State == "skipped" {
					continue
				}
				if err = s.swarmArchive(tx, after, c, x, r.Owner); err != nil {
					return err
				}
				x.State = "cancelled"
				x.resetCheck()
			}
		}
		if err = c.event(tx, nil, "parent_"+action, "", "", "", 0); err != nil {
			return err
		}
		if err = s.swarmAdvance(tx, after, c); err != nil {
			return err
		}
		if action != "cancel" {
			if err = s.cascadeSwarm(tx, after, c, nil, action); err != nil {
				return err
			}
		}
	}
	return nil
}

func (v *swarmStep) liveChild(q querier) bool {
	if v.Child == "" {
		return false
	}
	var state string
	return q.QueryRow("SELECT state FROM swarm_runs WHERE id=?", v.Child).Scan(&state) != nil || state == "running" || state == "paused"
}
func (s *Server) childSummaries(q querier, r *swarmRun, a *actor) ([]obj, error) {
	var list []obj
	for _, v := range r.Steps {
		if v.Child == "" {
			continue
		}
		child, err := swarmLoad(q, v.Child)
		if err != nil {
			return nil, err
		}
		var done, blocked, skipped, queued, doing, waitingReview int
		// Only an owner with actual access to both workspaces sees names.
		// An upstream agent only needs aggregate receipts, never a roster.
		showNames := a.isHuman() && s.swarmCanRead(q, child, a)
		seen := map[string]bool{}
		names := []string{}
		for _, x := range child.Steps {
			if showNames && x.Task != "" && !seen[x.Worker] {
				names = append(names, s.principalName(q, child.Group, x.Worker))
				seen[x.Worker] = true
			}
			switch x.State {
			case "queued":
				queued++
			case "doing":
				doing++
			case "ready_review", "review":
				waitingReview++
			case "done":
				done++
			case "blocked", "stale", "frozen":
				blocked++
			case "skipped":
				skipped++
			}
		}
		item := obj{"step": v.Key, "state": child.State, "done": done, "total": len(child.Steps), "blocked": blocked, "skipped": skipped, "at": child.Updated}
		item["queued"], item["doing"], item["review"] = queued, doing, waitingReview
		if showNames {
			item["workers"] = names
		}
		if showNames || a.ID == v.Worker {
			item["id"] = v.Child
		}
		list = append(list, item)
		if a.isAgent() && a.ID != v.Worker {
			v.Child = ""
			v.Children = nil
		}
	}
	return list, nil
}
