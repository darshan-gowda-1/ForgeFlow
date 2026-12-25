import React, { useState } from "react";
import {
  Activity,
  Box,
  Check,
  CircleAlert,
  Clock3,
  GitFork,
  Layers3,
  Play,
  Server,
  Timer,
  Workflow,
  X,
  ArrowUpRight,
  ChevronRight,
} from "lucide-react";
export type Row = Record<string, any>;
export const duration = (ms: number) =>
  ms < 1000
    ? Math.max(0, ms) + " ms"
    : ms < 60000
      ? (ms / 1000).toFixed(1) + "s"
      : Math.floor(ms / 60000) + "m " + Math.floor((ms / 1000) % 60) + "s";
export const stamp = (ms: number) => new Date(ms).toLocaleTimeString("en-GB");
export const date = (ms: number) =>
  new Date(ms).toLocaleDateString("en-GB", { month: "short", day: "numeric" }) +
  " · " +
  stamp(ms);
export const title = (s: string) => s[0].toUpperCase() + s.slice(1);
export const total = (rows: Row[], ...states: string[]) =>
  rows.reduce(
    (n, x) => n + (!states.length || states.includes(x.state) ? x.n : 0),
    0,
  );
export const online = (d: Row) =>
  d.workers.filter((w) => d.now - w.seen < d.lease_ms);
export function Logo() {
  return (
    <div className="brand">
      <svg width="32" height="32" viewBox="0 0 32 32">
        <path fill="#ff844c" d="M1 9L16 1 31 9 16 17z" />
        <path fill="#ff6729" d="M1 13L16 21 31 13V19L16 27 1 19z" />
        <path fill="#d9501c" d="M1 22L12 28V32L1 26z" />
      </svg>
      ForgeFlow
    </div>
  );
}
export function Badge({ s }: { s: string }) {
  return (
    <span className={"badge " + s}>
      <i />
      {title(s)}
    </span>
  );
}
export function Empty({ children }) {
  return (
    <div className="empty">
      <Layers3 size={23} />
      {children}
    </div>
  );
}
export function Head({ children, action = null as React.ReactNode }) {
  return (
    <div className="head">
      <h3>{children}</h3>
      {action}
    </div>
  );
}
export function Metrics({ data: d }) {
  const workers = online(d),
    done = total(d.totals, "succeeded", "failed"),
    n = total(d.totals, "succeeded");
  const tiles = [
    [
      Workflow,
      "Workflow runs",
      total(d.totals),
      total(d.totals, "running") + " running",
      "orange",
    ],
    [
      Check,
      "Success rate",
      done ? ((100 * n) / done).toFixed(n == done ? 0 : 1) + "%" : "—",
      n + " succeeded",
      "green",
    ],
    [
      Server,
      "Online workers",
      workers.length,
      workers.reduce((n, w) => n + w.slots, 0) + " total slots",
      "blue",
    ],
    [
      Clock3,
      "Queue depth",
      total(d.tasks, "queued", "retry"),
      total(d.tasks, "running") + " in progress",
      "violet",
    ],
  ];
  return (
    <div className="tiles">
      {tiles.map(([Icon, label, value, detail, c]: any) => (
        <section className="tile" key={label}>
          <div className="row">
            <span className={"icon " + c}>
              <Icon size={17} />
            </span>
            {label}
          </div>
          <div className="row base">
            <strong>{value}</strong>
            <small>{detail}</small>
          </div>
        </section>
      ))}
    </div>
  );
}
export function Trend({ data: d }) {
  const [period, set] = useState(15),
    end = Math.floor(d.now / 60000);
  const points = Array.from({ length: period }, (_, i) => {
    let m = end - period + 1 + i,
      r = d.trend.filter((a) => a.minute == m);
    return { m, n: total(r, "succeeded"), f: total(r, "failed") };
  });
  const top = Math.max(
    4,
    Math.ceil(Math.max(...points.map((x) => x.n + x.f)) / 4) * 4,
  );
  return (
    <section className="chart">
      <Head
        action={
          <select
            aria-label="Chart window"
            value={period}
            onChange={(e) => set(+e.target.value)}
          >
            <option value={15}>Last 15 min</option>
            <option value={30}>Last 30 min</option>
            <option value={60}>Last hour</option>
          </select>
        }
      >
        Task throughput
      </Head>
      <div className="legend">
        <span>
          <i className="green" />
          Succeeded <b>{points.reduce((s, p) => s + p.n, 0)}</b>
        </span>
        <span>
          <i className="red" />
          Failed <b>{points.reduce((s, p) => s + p.f, 0)}</b>
        </span>
        <small>Tasks / min</small>
      </div>
      <div className="plot">
        {[0, 1, 2, 3, 4].map((i) => (
          <div key={i} className="gridline" style={{ bottom: i * 25 + "%" }}>
            <span>{(top * i) / 4}</span>
          </div>
        ))}
        {points.map(({ m, n, f }, i) => (
          <div
            className="bar"
            key={m}
            title={
              stamp(m * 60000) + " · " + n + " succeeded, " + f + " failed"
            }
          >
            <div
              style={{
                height: (100 * f) / top + "%",
                background: "var(--red)",
              }}
            />
            <div style={{ height: (100 * n) / top + "%" }} />
            {i % (period / 5) === 0 && (
              <label>{stamp(m * 60000).slice(0, 5)}</label>
            )}
          </div>
        ))}
      </div>
    </section>
  );
}
export function WorkerList({ data: d, compact = false, action, admin }) {
  const all = compact ? d.workers.slice(0, 4) : d.workers;
  return (
    <section>
      <Head
        action={
          compact ? (
            <button className="link" onClick={() => action()}>
              View all <ChevronRight />
            </button>
          ) : null
        }
      >
        Worker fleet
      </Head>
      {!all.length ? (
        <Empty>No workers registered</Empty>
      ) : (
        all.map((w) => {
          let state =
            d.now - w.seen >= d.lease_ms
              ? "offline"
              : w.drain
                ? "draining"
                : "online";
          return (
            <div className="worker" key={w.id}>
              <div className="row">
                <span className="machine">
                  <Server size={17} />
                  <i className={state} />
                </span>
                <div className="grow">
                  <b>{w.id}</b>
                  <small>
                    {w.pool.toUpperCase()} · {state}
                  </small>
                </div>
                <div className="slots">
                  {w.used} / {w.slots} slots
                  <div className="meter">
                    <div style={{ width: (w.used * 100) / w.slots + "%" }} />
                  </div>
                </div>
                {!compact && admin && (
                  <button onClick={() => action(w)}>
                    {w.drain ? "Resume" : "Drain"}
                  </button>
                )}
              </div>
              {!compact && (
                <div className="detail">
                  CPU {w.cpu < 0 ? "—" : w.cpu + "%"} · RAM{" "}
                  {w.memory < 0 ? "—" : w.memory + "%"} · {w.dispatched} claims
                  · {w.kinds.split(",").join(", ")}
                </div>
              )}
            </div>
          );
        })
      )}
    </section>
  );
}
export function Runs({
  rows,
  open,
  now,
  heading,
  action = null as React.ReactNode,
}) {
  return (
    <section>
      <Head action={action}>{heading}</Head>
      <div className="scroll">
        <table>
          <thead>
            <tr>
              {["Workflow", "Run ID", "Status", "Duration", "Started", ""].map(
                (s) => (
                  <th key={s}>{s}</th>
                ),
              )}
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.id} onClick={() => open(r.id)} className="click">
                <td>
                  <button className="plain">
                    <Workflow size={16} />
                    {r.name}
                  </button>
                </td>
                <td>
                  <code>{r.id.slice(0, 8)}</code>
                </td>
                <td>
                  <Badge s={r.state} />
                </td>
                <td>{duration((r.ended || now) - r.created)}</td>
                <td>{date(r.created)}</td>
                <td>
                  <ChevronRight size={15} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {!rows.length && <Empty>No matching runs</Empty>}
    </section>
  );
}
export function Events({ rows, open = null as any }) {
  return (
    <section>
      <Head action={<span className="muted">{rows.length} events</span>}>
        Event log
      </Head>
      {rows.map((e) => (
        <div key={e.id} className="event">
          <code>{stamp(e.at)}</code>
          <i
            className={
              /failed|retry/i.test(e.message)
                ? "failed"
                : /succeeded/i.test(e.message)
                  ? "online"
                  : "running"
            }
          />
          <span>
            <b>{e.task}</b> {e.message}
          </span>
          {open && e.run && (
            <button className="link" onClick={() => open(e.run)}>
              {e.run.slice(0, 8)} <ArrowUpRight />
            </button>
          )}
          <small>{e.actor}</small>
        </div>
      ))}
      {!rows.length && <Empty>No matching events</Empty>}
    </section>
  );
}
