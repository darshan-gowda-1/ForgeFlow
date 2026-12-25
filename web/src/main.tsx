import React, { useState, useEffect, useRef } from "react";
import { createRoot } from "react-dom/client";
import "@fontsource-variable/inter/index.css";
import "@fontsource/ibm-plex-mono/latin-400.css";
import "@xyflow/react/dist/style.css";
import "./style.css";
import {
  Activity,
  ArrowLeft,
  ArrowUpRight,
  Box,
  ChevronRight,
  CircleAlert,
  Clock,
  Code2,
  Copy,
  Database,
  FileText,
  GitFork,
  KeyRound,
  Layers,
  LayoutDashboard,
  ListChecks,
  LogOut,
  Menu,
  Pause,
  Play,
  Plus,
  RefreshCw,
  Search,
  Server,
  Settings2,
  Square,
  Trash2,
  Workflow,
  X,
  Zap,
} from "lucide-react";
import {
  Badge,
  date,
  duration,
  Empty,
  Events,
  Head,
  Logo,
  Metrics,
  online,
  Row,
  Runs,
  Trend,
  WorkerList,
} from "./ui";
import { blank, Builder, Graph } from "./Graph";
const nav: any[] = [
  ["Overview", LayoutDashboard],
  ["Workflows", Workflow],
  ["Runs", ListChecks],
  ["Workers", Server],
  ["Queue", Layers],
  ["Failures", CircleAlert],
  ["Activity", Activity],
  ["Access", KeyRound],
  ["Settings", Settings2],
];
const linkKey = new URLSearchParams(location.hash.slice(1)).get("key");
if (linkKey) {
  sessionStorage.setItem("forgeKey", linkKey);
  history.replaceState(null, "", location.pathname);
}
function App() {
  const [sso, enableSSO] = useState(false);
  useEffect(() => {
    fetch("/auth/config")
      .then((r) => r.json())
      .then((v) => enableSSO(v.sso))
      .catch(() => {});
  }, []);
  const [key, auth] = useState(sessionStorage.getItem("forgeKey") || ""),
    [d, data] = useState<Row | null>(null),
    [live, status] = useState(false),
    [page, show] = useState("Overview"),
    [filter, search] = useState(""),
    [toast, say] = useState<any>(null),
    [drawer, menu] = useState(false),
    [run, inspect] = useState<Row | null>(null),
    [initial, edit] = useState<Row>(blank),
    [selection, choose] = useState(""),
    [secret, reveal] = useState(""),
    [busy, work] = useState(false);
  const timer = useRef(0),
    seq = useRef(0);
  function notify(msg, bad = false) {
    say({ msg, bad });
    clearTimeout(timer.current);
    timer.current = window.setTimeout(() => say(null), 4400);
  }
  function logout() {
    if (key.startsWith("ffs_"))
      fetch("/auth/logout", {
        method: "POST",
        headers: { Authorization: "Bearer " + key },
      }).catch(() => {});
    sessionStorage.removeItem("forgeKey");
    auth("");
    data(null);
    reveal("");
    show("Overview");
    inspect(null);
  }
  function go(name) {
    seq.current++;
    show(name);
    search("");
    menu(false);
    reveal("");
    choose("");
    window.scrollTo(0, 0);
  }
  async function request(path: string, body?: unknown) {
    try {
      let res = await fetch("/api/" + path, {
        method: body === undefined ? "GET" : "POST",
        headers: {
          Authorization: "Bearer " + key,
          "Content-Type": "application/json",
        },
        body: JSON.stringify(body),
      });
      let j = await res.json();
      if (!res.ok) {
        if (res.status === 401) logout();
        throw Error(j.error);
      }
      return j;
    } catch (e: any) {
      notify(e.message, true);
      return null;
    }
  }
  useEffect(() => {
    if (!key) return;
    let done = false,
      ws: WebSocket,
      retry: number;
    const connect = async () => {
      const first = await request("overview");
      if (done) return;
      if (!first) {
        retry = window.setTimeout(connect, 2500);
        return;
      }
      data(first);
      sessionStorage.setItem("forgeKey", key);
      ws = new WebSocket(
        (location.protocol === "https:" ? "wss://" : "ws://") +
          location.host +
          "/ws",
      );
      ws.onopen = () => ws.send(JSON.stringify(key));
      ws.onmessage = (e) => {
        if (!done) {
          data(JSON.parse(e.data));
          status(true);
        }
      };
      ws.onclose = () => {
        if (!done) {
          status(false);
          retry = window.setTimeout(connect, 1700);
        }
      };
    };
    connect();
    return () => {
      done = true;
      clearTimeout(retry);
      ws?.close();
    };
  }, [key]);
  async function open(id) {
    const n = ++seq.current;
    const r = await request("runs/" + id);
    if (r && n === seq.current) {
      inspect(r);
      go("Run details");
    }
  }
  useEffect(() => {
    if (!run || page !== "Run details") return;
    let ok = true;
    request("runs/" + run.id).then((r) => {
      if (ok && r) inspect(r);
    });
    return () => {
      ok = false;
    };
  }, [d, page, run?.id]);
  async function start(payload) {
    if (busy) return;
    work(true);
    let r = await request("runs", payload);
    if (r) {
      notify("Run submitted");
      await open(r.id);
    }
    work(false);
  }
  async function builder(f?: Row) {
    let doc = f
      ? await request("flows/" + f.name + "?version=" + f.version)
      : { spec: blank };
    if (doc) {
      edit(doc.spec);
      go("Builder");
    }
  }
  const toastBox = toast && (
    <div role="status" className={"toast " + (toast.bad ? "bad" : "")}>
      {toast.msg}
    </div>
  );
  if (!d)
    return (
      <div className="login">
        {toastBox}
        <section>
          <Logo />
          <h1>Connect to a workspace</h1>
          <p>Enter your ForgeFlow API key to open the operations console.</p>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              auth(String(new FormData(e.currentTarget).get("key")));
            }}
          >
            <input
              name="key"
              aria-label="API key"
              placeholder="ff_…"
              required
              type="password"
            />
            <button className="primary">
              Connect <ArrowUpRight />
            </button>
          </form>
          {sso && (
            <button
              style={{ marginTop: 16, width: "100%" }}
              onClick={() => location.assign("/auth/login")}
            >
              Sign in with SSO
            </button>
          )}
          {key && <button onClick={logout}>Reset connection</button>}
        </section>
      </div>
    );
  const admin = ["admin", "root"].includes(d.role),
    write = d.role !== "viewer";
  const find = (r: Row) =>
    JSON.stringify(r).toLowerCase().includes(filter.toLowerCase());
  const newFlow = write && (
    <button className="primary" onClick={() => builder()}>
      <Plus />
      New workflow
    </button>
  );
  const box = (
    <div className="search">
      <Search size={16} />
      <input
        placeholder="Filter results…"
        aria-label="Filter results"
        value={filter}
        onChange={(e) => search(e.target.value)}
      />
    </div>
  );
  const active =
    page === "Builder" ? "Workflows" : page === "Run details" ? "Runs" : page;
  const task = run?.tasks.find((t) => t.id === selection) || run?.tasks[0];
  const fleet = (
    <WorkerList
      data={d}
      admin={admin}
      action={async (w) => {
        if (await request("workers/" + w.id, { drain: !w.drain }))
          notify("Worker updated");
      }}
    />
  );
  const headLink = (name) => (
    <button className="link" onClick={() => go(name)}>
      View all <ChevronRight />
    </button>
  );
  const sub: any = {
    Overview: "Live activity across your workspace",
    Workflows: "Manage workflow definitions and their published versions",
    Runs: "Inspect the latest 100 executions",
    Workers: "Monitor capacity and drain workers before maintenance",
    Queue: "Up to 100 active tasks, ordered by priority",
    Failures: "Tasks that exhausted their retry budget",
    Activity: "The 100 most recent workspace events",
    Access: "Issue role-scoped keys and manage workspaces",
    Settings: "Configure scheduling and workload limits",
    Builder: "Design a workflow and publish a new version",
    "Run details": run?.id,
  };
  return (
    <div className="shell">
      {toastBox}
      {drawer && <div className="shade" onClick={() => menu(false)} />}
      <aside className={drawer ? "show" : ""}>
        <Logo />
        <div className="space">
          <span>{d.org.slice(0, 1).toUpperCase()}</span>
          <div>
            <b>{d.org}</b>
            <small>Workspace</small>
          </div>
        </div>
        <nav>
          {nav.map(
            ([name, Icon], i) =>
              ((name !== "Access" && name !== "Settings") || admin) && (
                <React.Fragment key={name}>
                  {[0, 3, 7].includes(i) && (
                    <label>
                      {i === 0
                        ? "Workspace"
                        : i === 3
                          ? "Infrastructure"
                          : "Administration"}
                    </label>
                  )}
                  <button
                    className={active === name ? "active" : ""}
                    onClick={() => go(name)}
                  >
                    <Icon />
                    {name}
                    {name === "Failures" && d.dead.length > 0 && (
                      <em>{d.dead.length}</em>
                    )}
                  </button>
                </React.Fragment>
              ),
          )}
        </nav>
        <div className="account">
          <div>
            <b>{d.label}</b>
            <small>{d.role} access</small>
          </div>
          <button
            title="Sign out"
            aria-label="Sign out"
            className="plain"
            onClick={logout}
          >
            <LogOut />
          </button>
        </div>
      </aside>
      <main>
        <header>
          <button className="mobile" onClick={() => menu(true)}>
            <Menu />
          </button>
          <span className="crumb">
            <Box /> Console <ChevronRight /> <b>{active}</b>
          </span>
          <div className="grow" />
          <span className="live">
            <i className={live ? "online" : "failed"} />
            {live ? "Live" : "Reconnecting"}
          </span>
          <div className="divider" />
          <button
            className="plain"
            title="Refresh data"
            aria-label="Refresh data"
            onClick={async () => {
              let view = await request("overview");
              if (view) {
                data(view);
                notify("Updated");
              }
            }}
          >
            <RefreshCw />
          </button>
        </header>
        <article>
          <div className="heading">
            <div>
              {["Builder", "Run details"].includes(page) && (
                <button className="link back" onClick={() => go(active)}>
                  <ArrowLeft />
                  {active}
                </button>
              )}
              <h1>{page === "Run details" ? run?.name : page}</h1>
              <p>{sub[page]}</p>
            </div>
            {["Overview", "Workflows"].includes(page)
              ? newFlow
              : ["Activity", "Runs", "Failures", "Queue"].includes(page)
                ? box
                : null}
          </div>
          {page === "Overview" && (
            <>
              <Metrics data={d} />
              <div className="split">
                <Trend data={d} />
                <WorkerList
                  data={d}
                  compact
                  admin={admin}
                  action={() => go("Workers")}
                />
              </div>
              <Runs
                heading="Recent runs"
                rows={d.runs.slice(0, 6)}
                open={open}
                now={d.now}
                action={headLink("Runs")}
              />
            </>
          )}
          {page === "Runs" && (
            <Runs
              heading="Execution history"
              rows={d.runs.filter(find)}
              open={open}
              now={d.now}
            />
          )}
          {page === "Workers" && fleet}
          {page === "Activity" && (
            <Events rows={d.events.filter(find)} open={open} />
          )}
          {page === "Workflows" && (
            <section>
              <Head action={box}>Published workflows</Head>
              {d.flows.filter(find).map((f) => (
                <div className="line" key={f.name + ":" + f.version}>
                  <span className="icon orange">
                    <Workflow />
                  </span>
                  <div className="grow">
                    <b>{f.name}</b>
                    <small>
                      v{f.version} ·{" "}
                      {f.next_at ? "Next " + date(f.next_at) : "Manual"}
                    </small>
                  </div>
                  {write && (
                    <>
                      <button onClick={() => builder(f)}>Edit</button>
                      <button
                        disabled={busy}
                        onClick={() =>
                          start({ name: f.name, version: f.version })
                        }
                      >
                        <Play />
                        Run
                      </button>
                    </>
                  )}
                </div>
              ))}
              {!d.flows.filter(find).length && (
                <Empty>No workflows found</Empty>
              )}
            </section>
          )}
          {page === "Builder" && (
            <Builder
              initial={initial}
              start={start}
              notify={notify}
              request={request}
              back={() => go("Workflows")}
            />
          )}
          {["Queue", "Failures"].includes(page) && (
            <section>
              <Head>
                {page === "Failures" ? "Dead-letter queue" : "Active tasks"}
              </Head>
              {(page === "Failures" ? d.dead : d.queue)
                .filter(find)
                .map((t) => (
                  <div className="line" key={t.run + t.id}>
                    <div className="grow">
                      <b>{t.id}</b>
                      <small>
                        {t.run.slice(0, 8)} · Attempt {t.attempt} ·{" "}
                        {t.error ||
                          t.pool + " / " + t.kind + " · Priority " + t.priority}
                      </small>
                    </div>
                    <Badge s={t.state || "failed"} />
                    <button onClick={() => open(t.run)}>Inspect</button>
                  </div>
                ))}
              {!(page === "Failures" ? d.dead : d.queue).filter(find)
                .length && (
                <Empty>
                  {page === "Failures" ? "No failed tasks" : "Queue is clear"}
                </Empty>
              )}
            </section>
          )}
          {page === "Run details" && run && (
            <>
              <div className="toolbar">
                <Badge s={run.state} />
                <code>{duration((run.ended || d.now) - run.created)}</code>
                <div className="grow" />
                {write && (
                  <>
                    {(["running", "paused"].includes(run.state)
                      ? [run.state === "paused" ? "resume" : "pause", "cancel"]
                      : run.state === "failed"
                        ? ["retry"]
                        : []
                    ).map((op) => (
                      <button
                        key={op}
                        onClick={async () => {
                          if (
                            op === "cancel" &&
                            !confirm("Cancel unfinished tasks?")
                          )
                            return;
                          if (await request("runs/" + run.id + "/" + op, {}))
                            await open(run.id);
                        }}
                      >
                        {op}
                      </button>
                    ))}
                    <button onClick={() => start({ flow: run.spec })}>
                      <Play />
                      Run again
                    </button>
                  </>
                )}
              </div>
              <section>
                <Head
                  action={
                    <span className="muted">{run.tasks.length} tasks</span>
                  }
                >
                  Execution graph
                </Head>
                <Graph
                  key={run.id}
                  flow={run.spec}
                  states={run.tasks}
                  selected={task.id}
                  choose={choose}
                />
              </section>
              <div className="split">
                <section>
                  <Head>Tasks</Head>
                  {run.tasks.map((t) => (
                    <div
                      key={t.id}
                      className={
                        "line click " + (t.id === task.id ? "chosen" : "")
                      }
                      onClick={() => choose(t.id)}
                    >
                      <Box size={15} />
                      <div className="grow">
                        <b>{t.id}</b>
                        <small>
                          {t.owner || t.pool} · {t.attempt}{" "}
                          {t.attempt === 1 ? "attempt" : "attempts"}
                        </small>
                      </div>
                      <Badge s={t.state} />
                    </div>
                  ))}
                </section>
                <section>
                  <Head>
                    {task.id} · {task.error ? "Error" : "Output"}
                  </Head>
                  <pre>
                    {task.error || JSON.stringify(task.result, null, 2)}
                  </pre>
                </section>
              </div>
              <Events rows={run.events} />
            </>
          )}
          {page === "Settings" && admin && (
            <section className="fields">
              <h3>Dispatch settings</h3>
              <form
                onSubmit={async (e) => {
                  e.preventDefault();
                  let v = new FormData(e.currentTarget);
                  if (
                    await request("settings", {
                      quota: Number(v.get("quota")),
                      policy: v.get("policy"),
                    })
                  )
                    notify("Saved settings");
                }}
              >
                <label>
                  Scheduling policy
                  <select name="policy" defaultValue={d.config.policy}>
                    {[
                      "resource",
                      "least-loaded",
                      "round-robin",
                      "weighted",
                      "priority",
                      "fair",
                    ].map((k) => (
                      <option key={k}>{k}</option>
                    ))}
                  </select>
                </label>
                <label>
                  Maximum active tasks
                  <input
                    name="quota"
                    type="number"
                    min="1"
                    max="1000000"
                    defaultValue={d.config.quota}
                  />
                </label>
                <button className="primary">Save settings</button>
              </form>
            </section>
          )}
          {page === "Access" && admin && (
            <>
              <section className="fields">
                <h3>Issue a key</h3>
                <form
                  className="toolbar"
                  onSubmit={async (e) => {
                    e.preventDefault();
                    let v = new FormData(e.currentTarget);
                    let role = v.get("role");
                    let r = await request(
                      role === "workspace" ? "tenants" : "keys",
                      { label: v.get("label"), role },
                    );
                    if (r) reveal(r.key);
                  }}
                >
                  <input
                    name="label"
                    placeholder="Key or workspace name"
                    required
                  />
                  <select name="role">
                    {[
                      "viewer",
                      "worker",
                      "operator",
                      "admin",
                      ...(d.role === "root" ? ["workspace"] : []),
                    ].map((k) => (
                      <option key={k} value={k}>
                        {k === "workspace" ? "New workspace" : k}
                      </option>
                    ))}
                  </select>
                  <button className="primary">Create</button>
                </form>
                {secret && (
                  <div>
                    Copy this key now. It is shown once.<pre>{secret}</pre>
                    <button onClick={() => reveal("")}>Dismiss</button>
                  </div>
                )}
              </section>
              <section>
                <Head>API keys</Head>
                {d.keys.map((k) => (
                  <div key={k.id} className="line">
                    <div className="grow">
                      <b>{k.label}</b>
                      <small>{k.role}</small>
                    </div>
                    {k.id !== "root" && k.id !== "fleet" && (
                      <button
                        onClick={async () => {
                          if (
                            confirm("Permanently revoke this key?") &&
                            (await request("keys/" + k.id, {}))
                          )
                            notify("Revoked");
                        }}
                      >
                        Revoke
                      </button>
                    )}
                  </div>
                ))}
              </section>
            </>
          )}
        </article>
      </main>
    </div>
  );
}
createRoot(document.getElementById("root")!).render(<App />);
