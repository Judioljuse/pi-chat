package server

// A Swarm belongs to a single coordinator's existing private workspace. Plans
// are small, topologically ordered and changed under the same SQLite writer as
// task updates. Never turn an ordinary dependsOn reference into a dispatch.
import (
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"pichat/internal/store"
)

const maxSwarmSteps = 32

var swarmKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)

// Only these fields can be supplied by a user or model. Task IDs, acceptance,
// version bindings, delivery state and authority always come from the server.
type swarmSpec struct {
	Team         *bool    `json:"team,omitempty"` // Requires an actual child plan before the parent can deliver.
	Key          string   `json:"key"`
	Title        string   `json:"title"`
	Brief        string   `json:"brief,omitempty"`
	Worker       string   `json:"worker"`
	Reviewer     string   `json:"reviewer,omitempty"`
	Needs        []string `json:"needs"`
	Outputs      []string `json:"outputs,omitempty"`
	Stage        int      `json:"stage"`
	Risk         string   `json:"risk,omitempty"`
	CheckMinutes int      `json:"checkMinutes"`
	Workspace    string   `json:"workspace,omitempty"`
	Fork         string   `json:"fork,omitempty"`
}

func (x swarmSpec) needsTeam() bool { return x.Team != nil && *x.Team }

type swarmRequest struct {
	Accept    bool         `json:"accept,omitempty"` // Only the assigned supervisor may combine acceptance with branch.
	Tasks     []adoptTask  `json:"tasks,omitempty"`
	Urgent    bool         `json:"urgent,omitempty"`
	Model     string       `json:"model,omitempty"`
	Allowed   []string     `json:"allowed,omitempty"`
	MaxTurns  *int         `json:"maxTurns,omitempty"`
	Helper    string       `json:"helper,omitempty"`
	Workspace string       `json:"workspace,omitempty"`
	Fork      string       `json:"fork,omitempty"`
	Pieces    []swarmPiece `json:"pieces,omitempty"`
	Through   int64        `json:"through,omitempty"`
	Action    string       `json:"action"`
	ID        string       `json:"id,omitempty"`
	Revision  int64        `json:"revision,omitempty"`
	Lead      string       `json:"lead,omitempty"`
	Goal         string       `json:"goal,omitempty"`
	WorkstreamID string       `json:"workstreamId,omitempty"`
	SourceSeq    int64        `json:"sourceSeq,omitempty"`
	Steps     []swarmSpec  `json:"steps,omitempty"`
	Limit     int          `json:"maxParallel,omitempty"`
	PerHost   int          `json:"perHost,omitempty"`
	Step      string       `json:"step,omitempty"`
	Worker    string       `json:"worker,omitempty"`
	Reviewer  string       `json:"reviewer,omitempty"`
	To        string       `json:"to,omitempty"`
	Text      string       `json:"text,omitempty"`
	branch    *swarmParent
	TaskID    string `json:"taskId,omitempty"`
	Wake      bool   `json:"wake,omitempty"`
	Channel   string `json:"channel,omitempty"`
	Op        string `json:"op,omitempty"`
	Before    int64  `json:"before,omitempty"`
	Narrator  string `json:"narrator,omitempty"`
}
type swarmInput struct {
	Task    string `json:"taskId"`
	Version int64  `json:"scopeVersion"`
	Seq     int64  `json:"deliverySeq"`
}
type swarmStep struct {
	swarmSpec
	Imported   bool         `json:"imported,omitempty"`
	Task       string       `json:"taskId,omitempty"`
	State      string       `json:"state"`
	Reason     string       `json:"reason,omitempty"`
	Inputs     []swarmInput `json:"inputs,omitempty"`
	Seq        int64        `json:"deliverySeq,omitempty"`
	Version    int64        `json:"scopeVersion,omitempty"`
	Attempt    int          `json:"attempt"`
	Due        int64        `json:"due,omitempty"`
	Reminders  int          `json:"reminders,omitempty"`
	Started    int64        `json:"startedAt,omitempty"`
	Updated    int64        `json:"updatedAt,omitempty"`
	Progress   string       `json:"progress,omitempty"`
	ProgressAt int64        `json:"progressAt,omitempty"`
	Child      string       `json:"child,omitempty"`
	Children   []string     `json:"children,omitempty"`
}
type swarmRun struct {
	Urgent       bool                     `json:"urgent,omitempty"`
	RelaySeq     int64                    `json:"relaySeq,omitempty"`
	Policies     map[string]swarmModel    `json:"policies,omitempty"`
	Narrative    *swarmNarrative          `json:"narrative,omitempty"`
	Pulse        int64                    `json:"pulse,omitempty"`
	PulseAt      int64                    `json:"pulseAt,omitempty"`
	WatchAt      int64                    `json:"watchAt,omitempty"`
	Stalled      bool                     `json:"stalled,omitempty"`
	Channels     map[string]*swarmChannel `json:"channels,omitempty"`
	Narrator     string                   `json:"narrator,omitempty"`
	ID           string                   `json:"id"`
	Group        string                   `json:"groupId"`
	Lead         string                   `json:"lead"`
	Owner        string                   `json:"owner"`
	Authority    int64                    `json:"authority"`
	Epochs       map[string]int64         `json:"epochs,omitempty"`
	Origin       string                   `json:"origin,omitempty"`
	Source       int64                    `json:"sourceSeq,omitempty"`
	Adopted      int64                    `json:"adopted"`
	State        string                   `json:"state"`
	Revision     int64                    `json:"revision"`
	Created      int64                    `json:"createdAt"`
	Updated      int64                    `json:"updatedAt"`
	Goal         string                   `json:"goal"`
	WorkstreamID string                   `json:"workstreamId,omitempty"`
	Limit        int                      `json:"maxParallel"`
	PerHost      int                      `json:"perHost"`
	Steps        []*swarmStep             `json:"steps"`
	Parent       *swarmParent             `json:"parent,omitempty"`
	HeldByParent bool                     `json:"heldByParent,omitempty"`
}

func (r *swarmRun) step(key string) *swarmStep {
	for _, v := range r.Steps {
		if v.Key == key {
			return v
		}
	}
	return nil
}
func (r *swarmRun) manager(a *actor) bool {
	return a.ID == r.Owner && a.isHuman() || a.ID == r.Lead && opsCommander(a) && (a.RunLabel == r.Group || a.RunLabel == r.Origin)
}

func (s *Server) swarmCanRead(q querier, r *swarmRun, a *actor) bool {
	if !a.canGroup(r.Group) || a.isHuman() && a.ID != r.Owner {
		return false
	}
	if a.isAgent() {
		if !opsCommander(a) || currentActor(q, a) != nil || !s.swarmLeader(q, r) {
			return false
		}
		if !r.manager(a) && (a.RunLabel != r.Group || !r.participant(a.ID) || !s.swarmWorker(q, r, a.ID)) {
			return false
		}
	}
	var ok bool
	return q.QueryRow(`SELECT EXISTS(SELECT 1 FROM members WHERE group_id=? AND principal_id=?)`, r.Group, a.ID).Scan(&ok) == nil && ok
}
func swarmMissing() error { return errf(404, "not_found", "协作不存在或你无权查看") }
func swarmConflict() error {
	return errf(409, "swarm_changed", "协作状态已变化，请刷新后重试")
}
func swarmLoad(q querier, id string) (*swarmRun, error) {
	var raw string
	if err := q.QueryRow("SELECT plan FROM swarm_runs WHERE id=?", id).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, swarmMissing()
		}
		return nil, err
	}
	var r swarmRun
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return nil, err
	}
	return &r, nil
}
func (s *Server) swarmSave(tx *sql.Tx, after *[]func(), r *swarmRun) error {
	r.Updated = now()
	r.Revision++
	if err := s.swarmPulse(tx, after, r); err != nil {
		return err
	}
	next := r.WatchAt
	if r.State == "running" {
		for _, v := range r.Steps {
			if v.Due > 0 && (next == 0 || v.Due < next) {
				next = v.Due
			}
		}
	}
	_, err := tx.Exec(`INSERT INTO swarm_runs(id,group_id,lead_id,origin,source_seq,state,revision,plan,created_at,updated_at,next_check,workstream_id)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET plan=excluded.plan,state=excluded.state,revision=excluded.revision,updated_at=excluded.updated_at,next_check=excluded.next_check,workstream_id=excluded.workstream_id`, r.ID, r.Group, r.Lead, r.Origin, r.Source, r.State, r.Revision, mustJSON(r), r.Created, r.Updated, next, r.WorkstreamID)
	if err != nil {
		return err
	}
	return s.emit(tx, after, r.Group, "swarm", obj{"groupId": r.Group, "id": r.ID, "revision": r.Revision})
}
func (s *Server) swarmLocalLeader(q querier, r *swarmRun) bool {
	var ok bool
	return q.QueryRow(`SELECT EXISTS(SELECT 1 FROM principals a JOIN groups g ON g.work_of=a.id JOIN members m ON m.group_id=g.id AND m.principal_id=a.id
  JOIN principals o ON o.id=a.owner_id WHERE g.id=? AND a.id=? AND a.owner_id=? AND a.handoff_note_seq=? AND a.deleted_at IS NULL AND a.successor_id IS NULL AND a.disabled=0 AND o.disabled=0 AND o.deleted_at IS NULL
  AND EXISTS(SELECT 1 FROM members WHERE group_id=g.id AND principal_id=o.id))`, r.Group, r.Lead, r.Owner, r.Authority).Scan(&ok) == nil && ok && s.swarmSource(q, r) && s.relayLive(q, r)
}
func (s *Server) swarmWorker(q querier, r *swarmRun, id string) bool {
	if id == "" || id == r.Lead || !directBoss(q, id, r.Lead) || !ownerAgentInGroup(q, r.Owner, r.Group, id) || !s.canCommand(q, r.Lead, id, r.Group) {
		return false
	}
	// A replacement bridge may use the same principal. Prior assignments
	// belong only to the identity that was authorized when planned.
	if epoch, bound := r.Epochs[id]; bound {
		var current int64
		return q.QueryRow("SELECT handoff_note_seq FROM principals WHERE id=?", id).Scan(&current) == nil && current == epoch
	}
	return true
}
func (s *Server) swarmResolve(q querier, r *swarmRun, who string) (string, error) {
	id, err := s.resolveAssignee(q, &actor{ID: r.Lead}, r.Group, who)
	if err != nil {
		return "", err
	}
	if !s.swarmWorker(q, r, id) {
		return "", badRequest("执行者和审核人必须是有指挥权限的直属下属")
	}
	return id, nil
}

func (r *swarmRun) bindWorker(q querier, id string) error {
	if id == "" {
		return nil
	}
	var epoch int64
	if err := q.QueryRow("SELECT handoff_note_seq FROM principals WHERE id=?", id).Scan(&epoch); err != nil {
		return err
	}
	if r.Epochs == nil {
		r.Epochs = make(map[string]int64)
	}
	r.Epochs[id] = epoch
	return nil
}

func (s *Server) swarmPlan(tx *sql.Tx, a *actor, req swarmRequest) (*swarmRun, error) {
	if len(req.Steps) == 0 || len(req.Steps) > maxSwarmSteps {
		return nil, badRequest("协作需要 1 到 32 个步骤")
	}
	goal, err := taskGoal(req.Goal)
	if err != nil || goal == "" {
		return nil, badRequest("请填写 1 到 300 字的协作目标")
	}
	if req.Limit == 0 {
		req.Limit = 4
	}
	if req.PerHost == 0 {
		req.PerHost = min(2, req.Limit)
	}
	if req.Limit < 1 || req.Limit > 10 || req.PerHost < 1 || req.PerHost > req.Limit {
		return nil, badRequest("并行上限为 1 到 10，同机上限不能超过并行上限")
	}
	r := &swarmRun{Urgent: req.Urgent, ID: store.NewID("sw_"), Created: now(), State: "running", Goal: goal, WorkstreamID: strings.TrimSpace(req.WorkstreamID), Limit: req.Limit, PerHost: req.PerHost, Lead: req.Lead}
	if r.WorkstreamID != "" {
		ownerID := s.ownerOfActor(tx, a)
		if err := s.checkWorkstreamOwner(tx, ownerID, r.WorkstreamID); err != nil {
			return nil, err
		}
	}
	if req.branch != nil {
		r.Parent = req.branch
		r.Origin = req.branch.Group
	} else if a.isAgent() {
		if !opsCommander(a) || req.SourceSeq <= 0 || req.Lead != "" && req.Lead != a.ID {
			return nil, controlDenied()
		}
		r.Lead = a.ID
		r.Origin = a.RunLabel
		r.Source = req.SourceSeq
	}
	if err := tx.QueryRow(`SELECT g.id,a.owner_id,a.handoff_note_seq FROM principals a JOIN groups g ON g.work_of=a.id WHERE a.id=?`, r.Lead).Scan(&r.Group, &r.Owner, &r.Authority); err != nil {
		return nil, swarmMissing()
	}
	if a.isHuman() && r.Owner != a.ID || a.isAgent() && r.Authority != a.AuthorityVersion || !s.swarmLocalLeader(tx, r) {
		return nil, controlDenied()
	}
	if r.Origin != "" {
		if _, err = s.role(tx, a, r.Origin); err != nil {
			return nil, err
		}
	}
	r.Adopted = now()
	seen := map[string]int{}
	for _, x := range req.Steps {
		title, err := cleanTaskTitle(x.Title)
		if err != nil {
			return nil, err
		}
		x.Title = title
		if !swarmKey.MatchString(x.Key) || seen[x.Key] != 0 {
			return nil, badRequest("步骤标识须唯一，只能用 1 至 32 个字母、数字、下划线或连字符")
		}
		if x.Stage == 0 {
			x.Stage = 1
		}
		if x.CheckMinutes == 0 {
			x.CheckMinutes = 30
		}
		if x.Stage < 1 || x.Stage > maxSwarmSteps || x.CheckMinutes < 1 || x.CheckMinutes > 1440 || !validRisk(x.Risk) || utf8.RuneCountInString(x.Brief) > 2000 {
			return nil, badRequest("检查阶段、风险、步骤说明及跟进时间")
		}
		x.Brief = cleanTaskNote(x.Brief)
		if x.Workspace != "" && x.Workspace != "inherit" && x.Workspace != "worktree" && x.Workspace != "clone" {
			return nil, badRequest("无效的协作工作目录模式")
		}
		if x.Fork != "" && !slices.Contains(x.Needs, x.Fork) {
			return nil, badRequest("上下文来源必须是已声明的前置步骤")
		}
		if x.Needs == nil {
			x.Needs = []string{}
		}
		for j, k := range x.Needs {
			if seen[k] == 0 || seen[k] > x.Stage || slices.Contains(x.Needs[:j], k) {
				return nil, badRequest("前置步骤必须排在当前步骤之前，阶段不能更晚，且不得重复")
			}
		}
		seen[x.Key] = x.Stage
		x.Worker, err = s.swarmResolve(tx, r, x.Worker)
		if err != nil {
			return nil, err
		}
		// Passing a whole Swarm to one supervisor is a team handoff by
		// default. Respect explicit solo assignments. Do not recursively
		// fan out, change imported plans, or expand an author + reviewer pair.
		soleLead := x.Team == nil && a.isAgent() && req.Action == "start" && r.Parent == nil && len(req.Steps) == 1 && x.Reviewer == ""
		if x.needsTeam() || soleLead {
			eligible := r.depth() < maxSwarmDepth && s.planningTeam(tx, &swarmRun{Lead: x.Worker, Owner: r.Owner})
			if x.needsTeam() && !eligible {
				return nil, teamUnavailable()
			}
			if eligible {
				x.Team = new(true)
			}
		}
		if x.Reviewer != "" {
			x.Reviewer, err = s.swarmResolve(tx, r, x.Reviewer)
			if err != nil {
				return nil, err
			}
			if x.Reviewer == x.Worker {
				return nil, independentRequired()
			}
		} else if x.Risk == "high" {
			return nil, independentRequired()
		}
		if err = r.bindWorker(tx, x.Worker); err != nil {
			return nil, err
		}
		if err = r.bindWorker(tx, x.Reviewer); err != nil {
			return nil, err
		}
		if len(x.Outputs) > 8 {
			return nil, badRequest("每个步骤最多指定 8 个交付文件")
		}
		for j, f := range x.Outputs {
			if f == "" || strings.ContainsAny(f, "/\\\r\n\x00") || f == "." || f == ".." || strings.TrimSpace(f) != f || utf8.RuneCountInString(f) > 200 || slices.Contains(x.Outputs[:j], f) {
				return nil, badRequest("交付文件请用不同的文件名，不要包含路径")
			}
		}
		r.Steps = append(r.Steps, &swarmStep{swarmSpec: x, State: "waiting", Updated: r.Created})
	}
	if err = s.chooseNarrator(tx, r, req.Narrator); err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Server) swarmStart(a *actor, req swarmRequest) (*swarmRun, error) {
	var r *swarmRun
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		if err := currentActor(tx, a); err != nil {
			return err
		}
		if !s.swarmEnabled() {
			return controlDenied()
		}
		if err := checkDirections(tx, a); err != nil {
			return err
		}
		// A repeated tool call after a lost response must never dispatch a second team.
		if a.isAgent() && opsCommander(a) && req.SourceSeq > 0 {
			var id string
			err := tx.QueryRow(`SELECT id FROM swarm_runs WHERE lead_id=? AND origin=? AND source_seq=?`, a.ID, a.RunLabel, req.SourceSeq).Scan(&id)
			if err == nil {
				r, err = swarmLoad(tx, id)
				if err != nil {
					return err
				}
				if !s.swarmCanRead(tx, r, a) {
					return swarmMissing()
				}
				return nil
			}
			if err != sql.ErrNoRows {
				return err
			}
			// Don't send the same work down both routes if the model
			// delegated it before deciding to open a plan.
			if a.ExecutionID != "" {
				var delegated bool
				if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM run_effects WHERE agent_id=? AND execution_id=? AND kind='delegated')`,
					a.ID, a.ExecutionID).Scan(&delegated); err != nil {
					return err
				}
				if delegated {
					return swarmConflict()
				}
			}
			if handled, plan, err := s.resolveIntent(tx, after, a, &req); handled || err != nil {
				r = plan
				return err
			}
		}
		var err error
		r, err = s.swarmPlan(tx, a, req)
		if err != nil {
			return err
		}
		if err = s.registerSwarm(tx, after, a, r); err != nil {
			return err
		}
		if err = s.swarmLink(tx, after, a, r); err != nil {
			return err
		}
		return s.swarmAdvance(tx, after, r)
	})
	return r, err
}

func (s *Server) swarmEnabled() bool {
	return s.toolEnabled("swarm") && s.toolEnabled("delegate") && s.toolEnabled("task_update") && s.toolEnabled("send_message")
}

func (s *Server) registerSwarm(tx *sql.Tx, after *[]func(), a *actor, r *swarmRun) error {
	var err error
	var n int
	if err = tx.QueryRow("SELECT count(*) FROM swarm_runs WHERE lead_id=? AND state IN ('running','paused')", r.Lead).Scan(&n); err != nil {
		return err
	}
	if n >= 10 || !s.rl.allow("swarm:start:"+r.Lead, 20, time.Hour) {
		return errf(429, "rate_limited", "协作数量已达上限，请先结束不再使用的协作")
	}
	if err = s.swarmSave(tx, after, r); err != nil {
		return err
	}
	if err = recordEffect(tx, a, "swarm", r.ID); err != nil {
		return err
	}
	if err = r.event(tx, nil, "start", a.ID, "", r.Goal, 0); err != nil {
		return err
	}
	return nil
}
