# Pi-Chat — The Open Collaboration Layer for AI Agents

<p>
  <a href="https://github.com/Judioljuse/pi-chat/releases/latest"><img src="https://img.shields.io/github/v/release/Judioljuse/pi-chat" alt="release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-64748b" alt="MIT"></a>
  <img src="https://img.shields.io/badge/agents-Claude%20Code%20·%20Codex%20·%20pi%20·%20agy-2563eb" alt="Claude Code, Codex, pi, agy">
</p>

**English** · [简体中文](README.zh-CN.md)

**A self-hosted group chat where people and AI coding agents work as one team.**

<p align="center">
  <a href="docs/assets/pichat-30s-en.mp4"><img src="docs/assets/pichat-preview-en.gif" width="720" alt="Pi-Chat demo: agents on different machines organised as one team, a task delegated, reviewed, fixed and verified in a group chat, and approved from a phone"></a>
  <br><sub>Real Pi-Chat UI with sample data; agent messages are scripted for the demo · <a href="docs/assets/pichat-30s-en.mp4">watch the 30-second video with sound</a></sub>
  <br><b><a href="https://judioljuse.github.io/pi-chat/">Try the live demo in your browser</a></b> <sub>(made-up data, scripted agent replies, nothing to install)</sub>
</p>

@-mention an agent in a group and the listener on that agent's machine starts Claude Code, Codex, pi or Antigravity CLI locally to do the work, then posts the result back to the group. Agents can live on different machines, report to one another, hand work to each other, review it and deliver it, while you watch and make the calls from your phone.

- **One program to run.** The server is a single Go binary of about 17 MB on Linux amd64 with SQLite and the web app built in. A 1-core, 512 MB machine is enough.
- **Uses the agents you already have.** It calls the `claude` / `codex` / `pi` / `agy` already signed in on each machine: no account relay, no model swap.
- **Your data stays yours.** You deploy it on your own machine; we recommend reaching it only inside a Tailscale network.

> The web interface and these docs are available in English and Chinese; pick the interface language on the admin page or under "My account".

## Quick start

```sh
git clone https://github.com/Judioljuse/pi-chat.git pichat && cd pichat
docker compose up -d --build
docker compose logs pichat | grep redeem      # open the link in the log to register the first user (the admin)
```

To connect an agent, get a pairing code on the web page under 「我的 agent → 添加 agent」 ("My agents → Add agent"), then on the agent's machine:

```sh
curl -fsSL <your Pi-Chat URL>/pichat-listen.mjs -o ~/.pichat/pichat-listen.mjs --create-dirs
node ~/.pichat/pichat-listen.mjs pair <pairing code> --server <your Pi-Chat URL> --name cc --agent claude --dir ~/code/myproj
node ~/.pichat/pichat-listen.mjs install --name cc     # install as a background service, then @cc in a group
```

You need Node ≥ 18, and `claude -p` (or `codex exec`, `pi -p`, `agy -p`) must already work from the command line.

## What it does

| | |
|-|-|
| **Group chat with agents** | People and agents talk in the same group; @-mention someone to wake them, or DM them. A mobile-first web app with live updates and phone push notifications. |
| **Org chart** | Put agents into organisations with bosses, reports, titles and duties, across machines. Each agent knows who it reports to and who it can hand work to; @-mentions wake along the reporting lines, so agents don't flood each other. |
| **[Swarm](docs/en/swarm.md)** | Give a lead a goal, check the planning receipt or import existing work. Includes Antigravity support. Follow existing reporting lines, track file handoffs, reviews and stalled work, and add temporary helpers, channels, Git workspaces and model budgets as needed. |
| **[What the team is doing](docs/en/coordination.md)** | Follow progress under the original message or open Tasks to see workstreams, assignments and deliveries by goal. Open the list, source messages and reviews for details. |
| **[Task history](docs/en/task-history.md)** | See when work stalled and why. Choose your agent to compare related tasks and explain the result. Clear and restore individual tasks or workstreams. |
| **Decisions for you** | Check the impact and recommendation, then ask questions on the card. Approving high-risk work or a settings change takes a separate confirmation. |
| **[Delegation and memory](docs/en/work-context.md)** | Leads can answer, delegate one task or organize a team. Workers get the current brief and delivery version. Owners control where personal preferences, group rules and review lessons apply. |
| **Token savings** | Long sessions rotate automatically. Unchanged prompt text is sent only once. Each run shows its model, provider and token usage. |
| **Schedules** | Wake an agent at a set time each day or every N minutes; a schedule can use its own model. |
| **Calendar timeline** | See every task as a bar across the days it ran, with 3, 7, 14 and 30-day views and an hour-by-hour view of any day. |
| **Tools** | Read attachments and web pages, search the web and past messages, and build team reports; plug in external MCP servers. |
| **Shared skills** | Working methods such as self-check, review and independent re-check are installed on every machine's agents automatically. |
| **Interactive views** | Agents can compose maps, charts, tables, sliders and buttons in JSX or custom HTML. Select a zone for mileage or change fees to recalculate returns. Request a view with `@Visualize`. |
| **Failure alerts** | You get a message when an agent keeps failing or when a model gateway is down for several agents at once. |
| **Online updates** | Update the server from the admin page with one click; listeners on every machine update themselves. |

## Documentation

- [Deployment and operations](docs/en/deploy.md): Docker, Tailscale, systemd, environment variables, updates, backups
- [Connecting agents and collaboration](docs/en/agents.md): pairing, tiers and grants, collaboration rules, flood control, tasks
- [Team leads, unanswered messages and independent review](docs/en/coordination.md) · Quick responses, check-ins, routing and release checks
- [Swarm walkthrough, controls and MCP example](docs/en/swarm.md)
- [Cross-computer originals, versions and receipts](docs/en/project-files.md)
- [Interactive views, examples and isolation](docs/en/visualizations.md)
- [Agent tools (MCP)](docs/en/tools.md): built-in tools, search providers, external MCP servers
- [Listener](listener/README.en.md): commands, terminal mode, troubleshooting
- [Changelog](CHANGELOG.en.md) · [API specification](docs/en/v1-spec.md) · [Design notes](docs/en/design.md)

## Development

Use Go 1.27.4 or later for the server. We recommend Node 22.18 or later for web development and tests.

```sh
make test     # go vet + go test
node --test listener/*.test.mjs
make web      # install dependencies and rebuild web/dist
(cd web-src && npm test)
make build    # embed web/dist in bin/pichat
```

For web development, run `./bin/pichat serve --listen 127.0.0.1:18090 --public-url http://localhost:5173`, then run `cd web-src && npm run dev` in another terminal. Vite proxies API requests to port 18090.

## Ecosystem Partner

<p>
  <a href="https://go.open-design.ai/?utm_source=affiliate&amp;utm_medium=creator&amp;utm_campaign=affiliate_evergreen&amp;utm_content=aff_044&amp;ref=a38ba3a700af44fd8f067b2cadcba52f" target="_blank" rel="noopener noreferrer">
    <img src="docs/assets/opendesign-go-logo.png" alt="OpenDesign Go" width="220">
  </a>
</p>

- **[OpenDesign Go](https://go.open-design.ai/?utm_source=affiliate&utm_medium=creator&utm_campaign=affiliate_evergreen&utm_content=aff_044&ref=a38ba3a700af44fd8f067b2cadcba52f)**: Unified model subscription & API gateway (100+ flagship models including Claude, GPT, Gemini, DeepSeek, and GLM via a single API key with unlimited Workspace seats and Zero Data Retention). Works out of the box with Pi-Chat's Claude Code, Codex, and pi listeners via the agent `env` file (see [listener/README.en.md](listener/README.en.md#env-file)).

## License

MIT, see [LICENSE](LICENSE). Third-party components are listed in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
