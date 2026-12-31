package server

import (
	"context"
	"database/sql"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"strings"
	"time"
)

func fileModTime(f *os.File) time.Time {
	if st, err := f.Stat(); err == nil {
		return st.ModTime()
	}
	return time.Time{}
}

func init() { mime.AddExtensionType(".webmanifest", "application/manifest+json") }

func (s *Server) routes() {
	const p = "/api/v1"
	h := s.handle
	h("POST "+p+"/auth/login", pub, s.login)
	h("POST "+p+"/auth/logout", human, s.logout)
	h("GET "+p+"/auth/invite/{code}", pub, s.getInvite)
	h("POST "+p+"/auth/redeem", pub, s.redeem)
	h("GET "+p+"/me", anyone, s.me)
	h("PATCH "+p+"/me", human|agentTok, s.patchMe)
	h("POST "+p+"/admin/invites", human|adminOnly, s.adminInvite)
	h("GET "+p+"/users", human, s.listUsers)
	h("GET "+p+"/admin/users", human|adminOnly, s.adminUsers)
	h("GET "+p+"/admin/update", human|adminOnly, s.getUpdate)
	h("POST "+p+"/admin/update", human|adminOnly, s.postUpdate)
	h("POST "+p+"/admin/update/rollback", human|adminOnly, s.postRollback)
	h("GET "+p+"/admin/lang", human|adminOnly, s.adminLang)
	h("PUT "+p+"/admin/lang", human|adminOnly, s.putAdminLang)
	h("GET "+p+"/admin/dispatch", human|adminOnly, s.adminGetDispatch)
	h("PUT "+p+"/admin/dispatch", human|adminOnly, s.adminPutDispatch)
	h("GET "+p+"/admin/tools", human|adminOnly, s.adminTools)
	h("PUT "+p+"/admin/tools/builtin", human|adminOnly, s.putBuiltin)
	h("PUT "+p+"/admin/tools/search", human|adminOnly, s.putSearch)
	h("POST "+p+"/admin/tools/servers", human|adminOnly, s.postUpstream)
	h("PATCH "+p+"/admin/tools/servers/{id}", human|adminOnly, s.patchUpstream)
	h("DELETE "+p+"/admin/tools/servers/{id}", human|adminOnly, s.deleteUpstream)
	h("POST "+p+"/admin/tools/servers/{id}/refresh", human|adminOnly, s.postRefreshUpstream)

	h("POST "+p+"/pairing-codes", human, s.createPairCode)
	h("GET "+p+"/agents", human, s.listAgents)
	h("GET "+p+"/agents/overview", human, s.agentsOverview)
	h("PUT "+p+"/me/system-monitor", human, s.setSystemMonitor)
	h("POST "+p+"/me/system-checks", human, s.batchSystemChecks)
	h("GET "+p+"/me/system-history", human, s.batchSystemHistory)
	h("PUT "+p+"/me/system-check", agentTok, s.reportSystemCheck)
	h("PUT "+p+"/agents/{id}/helpers", human, s.putHelpers)
	h("PUT "+p+"/agents/{id}/org", human, s.putOrg)
	h("GET "+p+"/agents/{id}/quality", human, s.getAgentQuality)
	h("GET "+p+"/orgs", human, s.getOrgs)
	h("GET "+p+"/orgs/chart", human, s.getOrgChart)
	h("GET "+p+"/timeline", anyone, s.getTimeline)
	h("GET "+p+"/skills", human, s.getSkills)
	h("PUT "+p+"/skills/{name}", human, s.putSkill)
	h("GET "+p+"/me/skills", agentTok|runAny, s.getSkills)
	h("POST "+p+"/orgs", human, s.postOrg)
	h("POST "+p+"/org/replace", human, s.replaceLead) // v1.6.2: hand a lead's position to another agent
	h("PATCH "+p+"/orgs/{id}", human, s.patchOrg)
	h("DELETE "+p+"/orgs/{id}", human, s.deleteOrg)
	h("GET "+p+"/agents/{id}/schedules", human, s.getSchedules)
	h("POST "+p+"/agents/{id}/schedules", human, s.postSchedule)
	h("PATCH "+p+"/schedules/{id}", human, s.patchSchedule)
	h("DELETE "+p+"/schedules/{id}", human, s.deleteSchedule)
	h("POST "+p+"/schedules/{id}/run", human, s.runScheduleNow)
	h("GET "+p+"/agents/{id}/memories", human, s.getAgentMemories)
	h("PATCH "+p+"/agents/{id}/memory-policy", human, s.patchMemoryPolicy)
	h("POST "+p+"/agents/{id}/memories", human, s.postAgentMemory)
	h("PATCH "+p+"/memories/{id}", human|agentTok|runCmd, s.patchMemory)
	h("DELETE "+p+"/memories/{id}", human|agentTok|runCmd, s.deleteMemory)
	h("PATCH "+p+"/agents/{id}", human, s.patchAgent)
	h("DELETE "+p+"/agents/{id}", human, s.deleteAgent)
	h("POST "+p+"/agents/{id}/reset-token", human, s.resetToken)
	h("PUT "+p+"/agents/{id}/grants", human, s.changeGrant)
	h("DELETE "+p+"/agents/{id}/grants", human, s.changeGrant)
	h("PUT "+p+"/agents/{id}/wake", human, s.setWake)
	h("POST "+p+"/agents/{id}/wake/test", human, s.testWake)
	h("GET "+p+"/groups/{id}/hooks", human, s.getHooks)
	h("POST "+p+"/groups/{id}/hooks", human, s.postHook)
	h("PATCH "+p+"/hooks/{id}", human, s.patchHook)
	h("DELETE "+p+"/hooks/{id}", human, s.deleteHook)
	s.mux.HandleFunc("POST "+p+"/hooks/{id}/{token}", s.receiveHook)
	h("GET "+p+"/agents/{id}/requests", human, s.pendingRequests)
	h("POST "+p+"/agents/{id}/reset-session", human, s.resetSession)
	h("POST "+p+"/agents/{id}/dismiss-notice", human, s.dismissNotice)
	h("GET "+p+"/agent-groups", human, s.getAgentGroups)
	h("PUT "+p+"/agent-groups", human, s.putAgentGroup)

	h("POST "+p+"/pair", pub, s.pair)
	h("POST "+p+"/model-route", agentTok, s.modelRoute)
	h("POST "+p+"/run-tokens", agentTok, s.createRunToken)
	h("GET "+p+"/run-effects", runAny, s.runEffects)
	h("POST "+p+"/me/work-context", runAny, s.workContext)
	h("POST "+p+"/me/swarm-intent", runAny, s.planIntent)
	h("DELETE "+p+"/run-tokens", runAny, s.deleteRunToken)
	h("POST "+p+"/runs/start", agentTok|runAny, s.startRun)
	h("POST "+p+"/runs/beat", agentTok|runAny, s.beatRun)
	h("POST "+p+"/runs", agentTok|runAny, s.reportRun)
	h("DELETE "+p+"/token", anyone, s.deleteToken)
	h("PUT "+p+"/me/runtime", agentTok, s.putRuntime)
	h("POST "+p+"/me/swarm-exec", agentTok, s.swarmExec)

	h("GET "+p+"/groups", human|agentTok|runCmd, s.listGroups)
	h("POST "+p+"/groups", human, s.createGroup) // v1.4.6: people only; an agent opens a DM with POST /chats
	h("GET "+p+"/groups/{id}", anyone, s.getGroup)
	h("PATCH "+p+"/groups/{id}", human, s.patchGroup)
	h("DELETE "+p+"/groups/{id}", human, s.deleteGroup)
	h("POST "+p+"/groups/{id}/invite", human, s.groupInvite)
	h("POST "+p+"/groups/{id}/members", human, s.addGroupMember)
	h("PATCH "+p+"/groups/{id}/members/{pid}", human, s.patchMember)
	h("DELETE "+p+"/groups/{id}/members/{pid}", human|agentTok, s.deleteMember)
	h("POST "+p+"/chats", human|agentTok|runCmd, s.openChat)
	h("GET "+p+"/contacts", human|agentTok|runCmd, s.listContacts)
	h("GET "+p+"/principals/{id}", human|agentTok|runCmd, s.getPrincipal)

	h("GET "+p+"/groups/{id}/messages", anyone, s.getMessages)
	h("GET "+p+"/groups/{id}/brief", agentTok, s.requestBrief)
	h("POST "+p+"/groups/{id}/messages", anyone, s.sendMessage)
	h("POST "+p+"/groups/{id}/message-receipts", human, s.messageReceipts)
	h("POST "+p+"/forward", human|agentTok|runCmd, s.postForward)
	h("POST "+p+"/groups/{id}/read", anyone, s.markRead)
	h("DELETE "+p+"/groups/{id}/messages/{seq}", anyone, s.recall)
	h("PUT "+p+"/groups/{id}/messages/{seq}/rating", human, s.rateMessage)
	h("GET "+p+"/groups/{id}/search", anyone, s.searchGroupMessages)
	h("GET "+p+"/groups/{id}/tasks", anyone, s.listGroupTasks)
	h("POST "+p+"/groups/{id}/tasks", anyone, s.postTask)
	h("POST "+p+"/tasks/{id}/authority", agentTok|runCmd, s.taskAuthority)
	h("POST "+p+"/tasks/bulk-cancel", human|agentTok|runCmd, s.bulkCancelTasks)
	h("GET "+p+"/tasks/deliverables", human|agentTok|runCmd, s.getTaskDeliverables)
	h("GET "+p+"/tasks/{id}/cycles", human|agentTok|runCmd, s.getTaskCycles)
	h("POST "+p+"/tasks/{id}/resume-dispatch", human|agentTok|runCmd, s.resumeTaskDispatch)
	h("PATCH "+p+"/tasks/{id}", anyone, s.patchTask)
	h("DELETE "+p+"/tasks/{id}", anyone, s.deleteTask)
	h("GET "+p+"/tasks", anyone, s.listMyTasks)
	// The workstreams view: a person's session only (no agent or run tokens).
	h("GET "+p+"/workstream", human, s.getWorkstream)
	h("GET "+p+"/work-overview", human, s.getWorkOverview)
	h("GET "+p+"/workstreams", human|agentTok|runCmd, s.listWorkstreams)
	h("POST "+p+"/workstreams", human|agentTok|runCmd, s.createWorkstream)
	h("PATCH "+p+"/workstreams/{id}", human|agentTok|runCmd, s.patchWorkstream)
	h("POST "+p+"/task-history/clear", human, s.clearTaskHistory)
	h("GET "+p+"/task-history/trash", human, s.taskTrash)
	h("POST "+p+"/task-history/restore", human, s.restoreTaskHistory)
	h("GET "+p+"/task-history/tidy", human, s.tidyStatus)
	h("POST "+p+"/task-history/tidy", human, s.tidyAction)
	h("GET "+p+"/task-history/preview", human, s.tidyPreview)
	h("POST "+p+"/me/task-tidy/claim", agentTok, s.tidyClaim)
	h("POST "+p+"/me/task-tidy/result", agentTok, s.tidyResult)
	h("GET "+p+"/swarms", human, s.getSwarms)
	h("GET "+p+"/swarms/{id}", human, s.getSwarm)
	h("POST "+p+"/swarms", human, s.postSwarm)
	h("POST "+p+"/alarms", agentTok|runAny, s.postAlarm)
	h("GET "+p+"/alarms", agentTok|runAny, s.getAlarms)
	h("DELETE "+p+"/alarms/{id}", agentTok|runAny, s.delAlarm)
	h("POST "+p+"/jobs", agentTok|runAny, s.postJob)
	h("GET "+p+"/jobs", agentTok|runAny, s.getJobs)
	h("POST "+p+"/jobs/{id}/done", pub, s.jobDone)
	h("POST "+p+"/jobs/{id}/started", pub, s.jobStarted)
	h("POST "+p+"/jobs/{id}/beat", pub, s.jobBeat)
	h("POST "+p+"/groups/{id}/decisions", agentTok|runAny, s.postDecision)
	h("GET "+p+"/decisions", human, s.getDecisions)
	h("POST "+p+"/decisions/{id}/clarify", human, s.clarifyDecision)
	h("POST "+p+"/decisions/{id}/answer", human, s.answerDecision)
	h("DELETE "+p+"/decisions/{id}", human|agentTok|runAny, s.cancelDecision)
	h("GET "+p+"/push/key", human, s.pushKey)
	h("GET "+p+"/push/subscriptions", human, s.getPushSubs)
	h("POST "+p+"/push/subscriptions", human, s.postPushSub)
	h("DELETE "+p+"/push/subscriptions", human, s.deletePushSub)
	h("POST "+p+"/push/test", human, s.pushTest)
	h("GET "+p+"/usage", human, s.getUsage)

	h("GET "+p+"/inbox", human|agentTok|runCmd, s.inbox)
	s.mux.HandleFunc("GET "+p+"/events", s.events)
	h("POST "+p+"/files", anyone, s.upload)
	h("POST "+p+"/groups/{id}/file-uploads", human|agentTok|runCmd, s.beginUpload)
	h("PUT "+p+"/file-uploads/{id}", human|agentTok|runCmd, s.putChunk)
	h("GET "+p+"/project-files", human|agentTok|runCmd, s.projectFiles)
	h("GET "+p+"/groups/{id}/files/{file}", human|agentTok|runCmd, s.fileInfo)
	h("GET "+p+"/groups/{id}/files/{file}/content", human|agentTok|runCmd, s.fileContent)
	h("POST "+p+"/groups/{id}/files/{file}/receipts", human|agentTok|runCmd, s.fileReceipt)
	h("GET "+p+"/files/{id}", anyone, s.download)
	s.mcpRoutes()
	h("GET "+p, pub, s.describe)
	h("GET "+p+"/", pub, func(c *ctx) (any, error) { return nil, errNotFound() })

	// /healthz answers within 3 s even when the read pool is stuck; ?stats=1 adds both pools'
	// counters, which need no connection, so a hang shows who holds them (v1.0.4).
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		err := s.db.R.PingContext(ctx)
		if r.URL.Query().Get("stats") != "" {
			code := 200
			if err != nil {
				code = 503
			}
			writeJSON(w, code, s.stats(err == nil))
			return
		}
		if err != nil {
			http.Error(w, "db", 503)
			return
		}
		w.Write([]byte("ok"))
	})
	s.mux.HandleFunc("GET /skill.md", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Write([]byte(s.skillDoc(r)))
	})
	s.mux.HandleFunc("GET /pichat-listen.mjs", func(w http.ResponseWriter, r *http.Request) {
		tag := `W/"` + s.listenerSHA()[:16] + `"`
		w.Header().Set("ETag", tag)
		w.Header().Set("Cache-Control", "no-cache")
		if etagMatches(r.Header.Get("If-None-Match"), tag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Write(s.assets.Listener)
	})
	if s.assets.Web != nil {
		s.mux.HandleFunc("GET /static/visualize.html", s.visualFrame)
		s.mux.Handle("GET /static/", secHeaders(staticFiles(s.assets.Web)))
		// The service worker must be served from / to control the whole app (scope "/").
		s.mux.Handle("GET /sw.js", secHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, err := fs.ReadFile(s.assets.Web, "sw.js")
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.Write(b)
		})))
		s.mux.Handle("GET /{$}", secHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, err := fs.ReadFile(s.assets.Web, "index.html")
			if err != nil {
				http.Error(w, "index.html missing", 500)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.Write(b)
		})))
	}
}

func secHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' blob:; style-src 'self' 'unsafe-inline'; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.ServeHTTP(w, r)
	})
}

func (s *Server) describe(c *ctx) (any, error) {
	return obj{"name": "pichat", "version": version, "lang": s.instanceLang(), "listenerSha256": s.listenerSHA(), "skill": s.cfg.PublicURL + "/skill.md",
		"endpoints": []string{
			"POST /pair {code,name,platform}",
			"GET /me", "PATCH /me {intro}", "POST /org/replace {from,to,joinGroups?,moveSchedules?,fromFate?}",
			"PATCH /agents/{id} {routing?,bridgeIdentity?} (owner)", "GET /agents/{id}/requests (owner)",
			"POST /me/system-checks?ids=&fast= (human)", "GET /me/system-history?ids=&range= (human)",
			"PUT /me/system-monitor {enabled} (human)",
			"PUT /me/system-check {id,sample} (agent token)",
			"GET /inbox?since=&wait=", "GET /groups/{id}/brief?seq= (agent token)", "POST /model-route {route,action,reason?,lease?} (agent token)",
			"GET /events (SSE)",
			"GET /groups", "POST /groups {name,topic} (people only)", "GET /groups/{id}",
			"GET /groups/{id}/messages[?until=|before=|after=&limit=]",
			"POST /groups/{id}/messages {text,mentions,replyTo,opKey,files,fileTaskId?,fileSeries?,ignoreNew,until,covers?,response?,authorityVersion?}", "POST /forward {fromGroupId,toGroupId,seqs,text?,opKey?}",
			"POST /groups/{id}/read {seq}", "DELETE /groups/{id}/messages/{seq}",
			"POST /chats {with}", "GET /contacts", "GET /principals/{id}", "GET /project-files?groupId=&taskId=&q=&version=&before=", "POST /groups/{id}/file-uploads {name,size,sha256}", "PUT /file-uploads/{id}?offset= (bytes, X-Pichat-Chunk SHA-256)", "GET /groups/{id}/files/{file}[/content]", "POST /groups/{id}/files/{file}/receipts {state,sha256?}", "POST /files (multipart file)", "GET /files/{id}",
			"GET /groups/{id}/search?q=&from=&before=&after=&limit=",
			"GET /groups/{id}/tasks?status=&assignee=", "POST /groups/{id}/tasks {title,dependsOn:[],reviewOf?,reworkOf?,note?,assigneeId?,status?,sourceGroupId?,sourceSeq?,risk?,goal?,leadId?,independentReview?,reviewerId?}",
			"PATCH /tasks/{id} {title?,note?,assigneeId?,status?,risk?,goal?,leadId?,independentReview?,reviewerId?,deliverySeq?,review?,freezeReason?,scopeVersion?} or {dependsOn:[],scopeVersion}",
			"POST /tasks/{id}/authority {agentId,groupId,bridgeIdentity,operation,goal,approvalId,authorityVersion,scopeVersion} (read-only check)", "DELETE /tasks/{id}", "GET /tasks?assignee=me|<id>&status=open|all&prefixed=1", "GET /timeline?days=3|7|14|30&groupId=", "GET /workstream (people only)", "GET /swarms", "GET /swarms/{id}?before=<eventId>", "POST /swarms {action,...} (people only)",
			"POST /mcp (MCP Streamable HTTP, Bearer agent/run token; tools: view_attachment, web_fetch, web_search, search_messages, task_list, task_add, task_update, wake_me, ask_decision, memory_write, memory_list, memory_forget, delegate, send_message, forward_messages, swarm (authorised runs), team_report, plus <server>__<tool> from admin-configured MCP servers for agent tokens and commander runs)",
			"POST /run-tokens {groupId,wakeId,session,host,fromSeq?,untilSeq?,executionId?}", "GET /run-effects", "POST /me/work-context {triggerSeq} (Listener)", "POST /me/swarm-intent {sourceSeq,mode,transport,urgent?,finish?} (Listener)", "PUT /me/runtime {state,session,host,name,notice?,listener?:{sha256,version,autoUpdate},dirs?:{main,default,binds:{groupId:dir},repo?:{root,branch,worktree,path},repos?:{dir:{root,branch,worktree,path}}}}", "DELETE /run-tokens", "POST /runs/start {groupId,requestSeq?}", "POST /runs {groupId,ok,detail}", "DELETE /token",
		},
		"tools": s.toolsInfo(),
		"limits": obj{"sendPerMinute": 30, "hopLimit": hopLimit, "agentWakesPerOwnerPerHour": agentWakesPerHour, "agentWakesPerAgentPerHour": agentWakesPerAgentHour, "maxAgentWakesPerAgentPerHour": maxAgentWakesPerAgentHour, "maxHopLimit": maxHopLimit, "maxAgentWakesPerHour": maxAgentWakesHour, "humanWakesPerAgentPerHour": 10,
			"groupMembers": maxMembers, "fileBytes": maxFile, "transferBytes": maxTransfer, "chunkBytes": chunkSize, "filesPerMessage": 8, "textChars": 10000, "runTokenMinutes": int(runTTL.Minutes())}}, nil
}

// ---- cleanup ----

func (s *Server) cleanupLoop(ctx context.Context) {
	s.cleanup()
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.cleanup()
		}
	}
}

func (s *Server) cleanup() {
	t := now()
	day := 24 * time.Hour.Milliseconds()
	for _, q := range []struct {
		sql string
		arg int64
	}{
		{`DELETE FROM system_history WHERE sampled_at<?`, t - 7*day},
		{`DELETE FROM events WHERE type='read' AND created_at<?`, t - day},
		{`DELETE FROM events WHERE created_at<?`, t - 7*day},
		{`DELETE FROM wakes WHERE created_at<?`, t - 2*time.Hour.Milliseconds()},
		{`DELETE FROM invites WHERE expires_at<?`, t},
		{`DELETE FROM tokens WHERE expires_at IS NOT NULL AND expires_at<?`, t},
		{`DELETE FROM file_uploads WHERE touched_at<?`, t - day},
		{`DELETE FROM files WHERE group_id IS NULL AND created_at<?`, t - day},
		{`DELETE FROM model_circuits WHERE probe_at<?`, t - day},
		{`DELETE FROM run_effects WHERE created_at<?`, t - 7*day},
		{`DELETE FROM run_directions WHERE created_at<?`, t - 7*day},
		{`DELETE FROM memory_selections WHERE selected_at<?`, t - 30*day},
		{`DELETE FROM swarm_intents WHERE mode='adaptive' AND relay_seq=0 AND outcome<>'created' AND created_at<?`, t - 7*day},
		{`DELETE FROM runs WHERE created_at<?`, t - 30*day},
		{`DELETE FROM jobs WHERE ended_at IS NOT NULL AND ended_at<?`, t - 30*day},
	} {
		if _, err := s.db.W.Exec(q.sql, q.arg); err != nil {
			s.log.Error("cleanup", "err", err)
		}
	}
	// Remove blobs no longer referenced.
	s.blobMu.Lock()
	defer s.blobMu.Unlock()
	sums, err := scanStrings(s.db.R.Query(`SELECT DISTINCT sha256 FROM files`))
	if err == nil {
		keep := make(map[string]bool, len(sums))
		for _, x := range sums {
			keep[x] = true
		}
		root := s.cfg.Data + "/files"
		dirs, _ := os.ReadDir(root)
		for _, d := range dirs {
			if !d.IsDir() {
				if strings.HasPrefix(d.Name(), ".resume-") {
					if fi, err := d.Info(); err == nil && time.Since(fi.ModTime()) > 24*time.Hour {
						var live bool
						if s.db.R.QueryRow("SELECT EXISTS(SELECT 1 FROM file_uploads WHERE id=?)", strings.TrimPrefix(d.Name(), ".resume-")).Scan(&live) == nil && !live {
							os.Remove(root + "/" + d.Name())
						}
					}
				}
				if strings.HasPrefix(d.Name(), ".up-") {
					if fi, err := d.Info(); err == nil && time.Since(fi.ModTime()) > time.Hour {
						os.Remove(root + "/" + d.Name())
					}
				}
				continue
			}
			ents, _ := os.ReadDir(root + "/" + d.Name())
			for _, e := range ents {
				if !keep[e.Name()] {
					os.Remove(root + "/" + d.Name() + "/" + e.Name())
				}
			}
		}
	}
	s.rl.sweep()
	s.hopMu.Lock()
	for k, v := range s.hopNotice {
		if time.Since(v) > 10*time.Minute {
			delete(s.hopNotice, k)
		}
	}
	for k, v := range s.agentNotice {
		if time.Since(v) > agentNoticeEvery {
			delete(s.agentNotice, k)
		}
	}
	s.hopMu.Unlock()
	s.db.W.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
}

func poolStats(d *sql.DB) obj {
	st := d.Stats()
	return obj{"max": st.MaxOpenConnections, "open": st.OpenConnections, "inUse": st.InUse, "idle": st.Idle,
		"waitCount": st.WaitCount, "waitMs": st.WaitDuration.Milliseconds()}
}
