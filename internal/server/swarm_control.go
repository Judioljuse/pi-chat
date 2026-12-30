package server

import (
	"database/sql"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

func (s *Server) swarmControl(a *actor, req swarmRequest) (*swarmRun, error) {
	var r *swarmRun
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		if err := currentActor(tx, a); err != nil {
			return err
		}
		var err error
		r, err = swarmLoad(tx, req.ID)
		if err != nil {
			return err
		}
		if !s.swarmCanRead(tx, r, a) {
			return swarmMissing()
		}
		if err = checkDirections(tx, a); err != nil {
			return err
		}
		action := req.Action
		v := r.step(req.Step)
		if req.Step != "" && v == nil {
			return swarmConflict()
		}
		if action == "spawn" || action == "release" {
			return s.helperControl(tx, after, r, a, req)
		}
		if action == "model" {
			return s.configureSwarmModel(tx, after, r, a, req)
		}
		if action == "summary" {
			return s.writeNarrative(tx, after, r, a, req)
		}
		if a.ID == r.Narrator {
			return controlDenied()
		}
		if action == "channel" {
			return s.swarmChannelControl(tx, after, r, a, req)
		}
		if action == "post" {
			text := cleanTaskNote(req.Text)
			if !s.swarmEnabled() || r.State == "cancelled" || text == "" || utf8.RuneCountInString(text) > 2000 {
				return badRequest("协作留言需 1 到 2000 字，协作必须有效")
			}
			if !r.manager(a) && (!r.participant(a.ID) || !s.swarmWorker(tx, r, a.ID)) {
				return controlDenied()
			}
			if req.To != "" && req.To != r.Lead {
				req.To, err = s.swarmResolve(tx, r, req.To)
				if err != nil {
					return err
				}
				if !slices.ContainsFunc(r.Steps, func(x *swarmStep) bool { return req.To == x.Worker || req.To == x.Reviewer }) {
					return controlDenied()
				}
			}
			if !s.rl.allow("swarm:post:"+a.ID, 120, time.Hour) {
				return errf(429, "rate_limited", "协作留言过于频繁")
			}
			// Mentions in plain text never dispatch a command.
			if err = recordEffect(tx, a, "swarm", r.ID); err != nil {
				return err
			}
			return s.boardPost(tx, after, r, v, a, req, text)
		}
		if !r.manager(a) {
			return controlDenied()
		}
		if req.Revision != r.Revision || r.State == "cancelled" || r.State == "completed" {
			return swarmConflict()
		}
		if action != "cancel" && action != "pause" && (!s.swarmEnabled() || !s.swarmLeader(tx, r)) {
			return controlDenied()
		}
		if action != "resume" && action != "cancel" && r.State == "paused" && action != "skip" && action != "reassign" && action != "limits" {
			return swarmConflict()
		}
		if action == "resume" || action == "cancel" || action == "pause" || action == "limits" {
			if v != nil {
				return swarmConflict()
			}
		} else if v == nil {
			return swarmConflict()
		}
		if err = r.event(tx, v, action, a.ID, "", "", 0); err != nil {
			return err
		}
		switch action {
		case "pause":
			r.State = "paused"
			if err = r.retire(tx, ""); err != nil {
				return err
			}
		case "resume":
			if r.State != "paused" || r.HeldByParent {
				return swarmConflict()
			}
			r.State = "running"
			if a.ID == r.Owner {
				r.Adopted = now()
			}
			for _, x := range r.Steps {
				if x.active() != "" && !x.liveChild(tx) {
					if err = s.swarmReissue(tx, after, r, x); err != nil {
						return err
					}
				} else if x.State == "ready_review" {
					x.Due = 0
				}
			}
		case "limits":
			if req.Limit < 1 || req.Limit > 10 || req.PerHost < 1 || req.PerHost > req.Limit {
				return badRequest("并行上限为 1 到 10，同机上限不能超过并行上限")
			}
			r.Limit = req.Limit
			r.PerHost = req.PerHost
		case "cancel", "skip":
			if v != nil && (v.State == "done" || v.State == "skipped") {
				return swarmConflict()
			}
			dropped := map[string]bool{}
			for _, x := range r.Steps {
				if action == "skip" && x != v && !slices.ContainsFunc(x.Needs, func(k string) bool { return dropped[k] }) {
					continue
				}
				dropped[x.Key] = true
				if x.State == "done" || x.State == "skipped" {
					continue
				}
				if err = s.swarmArchive(tx, after, r, x, a.ID); err != nil {
					return err
				}
				x.State = "skipped"
				x.Reason = ""
				if action == "cancel" {
					x.State = "cancelled"
				}
				x.resetCheck()
				if err = r.event(tx, x, x.State, a.ID, x.Worker, "", 0); err != nil {
					return err
				}
			}
			if action == "cancel" {
				r.State = "cancelled"
				if err = r.retire(tx, ""); err != nil {
					return err
				}
			}
		case "retry", "reassign":
			if v.State == "done" || v.State == "skipped" || v.State == "frozen" {
				return swarmConflict()
			}
			if v.Task != "" {
				t, err := s.loadTask(tx, v.Task)
				if err != nil {
					return err
				}
				if t.FreezeReason != "" {
					return controlDenied()
				}
			}
			if action == "retry" && (v.State == "queued" || v.State == "review") {
				if err = s.swarmReissue(tx, after, r, v); err != nil {
					return err
				}
				break
			}
			if action == "reassign" {
				if (req.Worker == "") == (req.Reviewer == "") || req.Reviewer != "" && v.Reviewer == "" {
					return swarmConflict()
				}
				who := req.Worker
				if req.Reviewer != "" {
					who = req.Reviewer
				}
				replacement, err := s.swarmResolve(tx, r, who)
				if err != nil {
					return err
				}
				if replacement == v.Reviewer || replacement == v.Worker || replacement == r.Narrator {
					return badRequest("请选择其他成员，并保持独立审核")
				}
				if err := r.bindWorker(tx, replacement); err != nil {
					return err
				}
				if req.Reviewer != "" {
					v.Reviewer = replacement
				} else {
					if v.needsTeam() && !s.planningTeam(tx, &swarmRun{Lead: replacement, Owner: r.Owner}) {
						return teamUnavailable()
					}
					v.Worker = replacement
				}
			} else if v.State != "stale" && v.State != "blocked" && v.State != "waiting" {
				return swarmConflict()
			}
			if err = s.swarmArchive(tx, after, r, v, a.ID); err != nil {
				return err
			}
			// A replacement cannot edit the old task or accept an old delivery.
			*v = swarmStep{swarmSpec: v.swarmSpec, State: "waiting", Updated: now(), Attempt: v.Attempt}
		default:
			return badRequest("未知的协作操作")
		}
		if err = recordEffect(tx, a, "swarm", r.ID); err != nil {
			return err
		}
		if err = s.swarmAdvance(tx, after, r); err != nil {
			return err
		}
		if action == "pause" || action == "resume" {
			return s.cascadeSwarm(tx, after, r, nil, action)
		}
		if action == "cancel" && r.Parent != nil {
			return s.swarmChildFinished(tx, after, r)
		}
		return nil
	})
	return r, err
}

// Keep the original timeline and receipts, but remove superseded cards
// from open-task counts, manager prompts and the live task list.
func (s *Server) swarmArchive(tx *sql.Tx, after *[]func(), r *swarmRun, v *swarmStep, by string) error {
	if v.Task != "" {
		if _, err := tx.Exec("UPDATE swarm_links SET archived=1 WHERE task_id=?", v.Task); err != nil {
			return err
		}
	}
	return s.swarmBlock(tx, after, r, v, by)
}

func (s *Server) swarmReissue(tx *sql.Tx, after *[]func(), r *swarmRun, v *swarmStep) error {
	if err := r.retire(tx, v.Key); err != nil {
		return err
	}
	v.resetCheck()
	action, to := "assign", v.Worker
	if v.State == "doing" {
		action = "continue"
	}
	if v.State == "review" {
		action, to = "review", v.Reviewer
	}
	return s.swarmNotify(tx, after, r, v, action, to, s.swarmBrief(tx, r, v, action))
}

func (s *Server) handleSwarm(a *actor, req swarmRequest) (obj, error) {
	if a.isAgent() && !opsCommander(a) {
		return nil, controlDenied()
	}
	req.ID = strings.TrimSpace(req.ID)
	var r *swarmRun
	var err error
	switch req.Action {
	case "adopt":
		r, err = s.swarmAdopt(a, req)
	case "start":
		r, err = s.swarmStart(a, req)
	case "branch":
		r, err = s.swarmBranch(a, req)
	case "status", "models":
		if req.ID == "" {
			return s.swarmIndex(a)
		}
		return s.swarmViewChannel(a, req.ID, req.Before, req.Channel)
	default:
		r, err = s.swarmControl(a, req)
	}
	if err != nil {
		return nil, err
	}
	return s.swarmViewChannel(a, r.ID, 0, "")
}
