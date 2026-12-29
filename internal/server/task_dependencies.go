package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

const maxTaskDependencies = 32

// nil is legacy (or an invalid new request); a non-nil empty slice declares a root.
type taskDependencies struct {
	DependsOn []string `json:"dependsOn"`
	ReviewOf  string   `json:"reviewOf,omitempty"`
	ReworkOf  string   `json:"reworkOf,omitempty"`
}

func (d taskDependencies) addTo(t obj) {
	if d.DependsOn != nil {
		t["dependsOn"] = d.DependsOn
	}
	if d.ReviewOf != "" {
		t["reviewOf"] = d.ReviewOf
	}
	if d.ReworkOf != "" {
		t["reworkOf"] = d.ReworkOf
	}
}

// A graph edit is a separate, versioned write. Check field presence before
// decoding so a null or misspelled link cannot silently turn into a partial edit.
func dependencyPatch(raw map[string]json.RawMessage, tool bool) ([]string, error) {
	for key := range raw {
		if strings.EqualFold(key, "reviewOf") || strings.EqualFold(key, "reworkOf") {
			return nil, badRequest("reviewOf 和 reworkOf 只能在创建时声明")
		}
		if key != "dependsOn" && strings.EqualFold(key, "dependsOn") {
			return nil, badRequest("无效的任务字段 %s", key)
		}
	}
	b, ok := raw["dependsOn"]
	if !ok {
		return nil, nil
	}
	var ids []string
	if json.Unmarshal(b, &ids) != nil || ids == nil {
		return nil, badRequest("dependsOn 必须是任务 ID 数组；无前置请传 []")
	}
	for key := range raw {
		if key != "dependsOn" && key != "scopeVersion" && !(tool && key == "taskId") {
			return nil, badRequest("请单独更新 dependsOn 并提供当前 scopeVersion")
		}
	}
	return ids, nil
}

// A predecessor can be newer than the edited task. Walk upstream in the
// writer transaction; UNION visits shared ancestors just once, even at joins.
func validateDependencyEdit(tx *sql.Tx, t *taskRow, ids []string) error {
	if t.ReviewOf != "" || t.ReworkOf != "" {
		return badRequest("不能修改审核或返工任务的前置依赖")
	}
	d := taskDependencies{DependsOn: ids}
	if err := d.resolve(tx, t.GroupID); err != nil {
		return err
	}
	var cycle bool
	err := tx.QueryRow(`WITH RECURSIVE upstream(id) AS (
		SELECT value FROM json_each(?)
		UNION
		SELECT edge.value FROM upstream u JOIN live_tasks parent ON parent.id=u.id
		JOIN json_each(parent.depends_on) edge WHERE parent.group_id=?
	) SELECT EXISTS(SELECT 1 FROM upstream WHERE id=?)`, mustJSON(ids), t.GroupID, t.ID).Scan(&cycle)
	if err != nil {
		return err
	}
	if cycle {
		return badRequest("前置依赖不能指向自身或形成循环")
	}
	return nil
}

func dependencyReceipt(t obj) string {
	ids, ok := t["dependsOn"].([]string)
	if !ok {
		return ""
	}
	text := " dependsOn=[" + strings.Join(ids, ",") + "]"
	for _, k := range []string{"reviewOf", "reworkOf"} {
		if id, ok := t[k].(string); ok {
			text += " " + k + "=" + id
		}
	}
	return text
}

// New cards only reference existing tasks. Edits additionally check reachability.
func (d *taskDependencies) resolve(tx *sql.Tx, gid string) error {
	if d.DependsOn == nil {
		return badRequest("必须提供 dependsOn；无前置任务请传 []")
	}
	if len(d.DependsOn) > maxTaskDependencies {
		return badRequest("前置任务最多 %d 个", maxTaskDependencies)
	}
	if d.ReviewOf != "" && d.ReworkOf != "" {
		return badRequest("reviewOf 和 reworkOf 不能同时设置")
	}
	var required []string
	if d.ReviewOf != "" || d.ReworkOf != "" {
		id := d.ReviewOf
		if d.ReworkOf != "" {
			id = d.ReworkOf
		}
		var original, frozen string
		var seq int64
		err := tx.QueryRow(`SELECT review_of, delivery_seq, freeze_reason FROM live_tasks WHERE id=? AND group_id=?`, id, gid).Scan(&original, &seq, &frozen)
		if errors.Is(err, sql.ErrNoRows) {
			return badRequest("前置任务必须是本群已有任务")
		}
		if err != nil {
			return err
		}
		if frozen != "" {
			return controlDenied()
		}
		if seq == 0 {
			return badRequest("审核或返工需要关联前置任务的交付消息")
		}
		if d.ReworkOf != "" {
			if original == "" {
				return badRequest("reworkOf 必须指向带 reviewOf 的审核任务")
			}
			required = append(required, original)
		}
		required = append(required, id)
	}
	seen := make(map[string]bool)
	ids := make([]string, 0, len(d.DependsOn)+len(required))
	for _, id := range required {
		seen[id] = true
		ids = append(ids, id)
	}
	explicit := make(map[string]bool)
	for _, id := range d.DependsOn {
		if explicit[id] {
			return badRequest("前置任务不能重复")
		}
		explicit[id] = true
		if !seen[id] {
			ids = append(ids, id)
		}
		seen[id] = true
	}
	if len(ids) > maxTaskDependencies {
		return badRequest("前置任务最多 %d 个", maxTaskDependencies)
	}
	if len(ids) != 0 {
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM live_tasks WHERE group_id=? AND id IN (SELECT value FROM json_each(?))`, gid, mustJSON(ids)).Scan(&n); err != nil {
			return err
		}
		if n != len(ids) {
			return badRequest("前置任务必须是本群已有任务")
		}
	}
	d.DependsOn = ids
	return nil
}
