import React, { useState, useMemo } from "react";
import {
  ReactFlow,
  Controls,
  Background,
  Handle,
  Position,
  MarkerType,
  applyNodeChanges,
  ReactFlowProvider,
  useReactFlow,
} from "@xyflow/react";
import {
  Box,
  Plus,
  Play,
  Trash2,
  Save,
  Check,
  Code2,
  GitBranch,
  X,
  Maximize2,
} from "lucide-react";
import YAML from "yaml";
import { Head, Badge, Row, Events, duration } from "./ui";
export const blank = {
  name: "untitled",
  tasks: [
    {
      id: "start",
      kind: "echo",
      input: "Hello ForgeFlow",
      retries: 2,
      pool: "cpu",
    },
  ],
};
function Card({ data, selected }) {
  return (
    <div
      className={"node " + (selected ? "selected " : "") + (data.state || "")}
    >
      <Handle type="target" position={Position.Left} />
      <span className="icon">
        <Box size={16} />
      </span>
      <div>
        <b>{data.id}</b>
        <small>
          {data.kind} · {data.pool || "cpu"}
        </small>
      </div>
      {data.state && <i className={data.state} title={data.state} />}
      <Handle type="source" position={Position.Right} />
    </div>
  );
}
const types = { card: Card };
function layout(tasks: Row[], states: Row[]) {
  const depth: Row = Object.create(null),
    visiting = new Set();
  function level(t) {
    if (t.id in depth && typeof depth[t.id] === "number") return depth[t.id];
    if (visiting.has(t.id)) return 0;
    visiting.add(t.id);
    return (depth[t.id] = Math.max(
      0,
      ...(t.depends_on || []).map((id) => {
        let p = tasks.find((a) => a.id === id);
        return p ? level(p) + 1 : 0;
      }),
    ));
  }
  let cols = tasks.map(level),
    counts: Row = {};
  return tasks.map((t, i) => {
    let col = cols[i],
      row = counts[col] || 0;
    counts[col] = row + 1;
    return {
      id: t.id,
      type: "card",
      width: 191,
      height: 65,
      measured: { width: 191, height: 65 },
      position: {
        x: t.x ?? col * 250,
        y: t.y ?? (row - (cols.filter((c) => c === col).length - 1) / 2) * 112,
      },
      data: { ...t, state: states.find((a) => a.id === t.id)?.state },
    };
  });
}
function GraphInner({
  flow,
  states = [],
  edit = null as any,
  choose,
  selected,
}: {
  flow: Row;
  states?: Row[];
  edit?: any;
  choose: any;
  selected: string;
}) {
  const base = useMemo(() => layout(flow.tasks, states), [flow, states]);
  const [positions, move] = useState<Row>({});
  const nodes = base.map((n) => ({
    ...n,
    position: positions[n.id] || n.position,
    selected: n.id === selected,
  }));
  const edges = flow.tasks.flatMap((t) =>
    (t.depends_on || []).map((id) => ({
      id: id + ">" + t.id,
      source: id,
      target: t.id,
      animated: states.find((s) => s.id === t.id)?.state === "running",
      style: { stroke: "#667081", strokeWidth: 1.7 },
      markerEnd: { type: MarkerType.ArrowClosed, color: "#7e899a" },
    })),
  );
  const link = (a, b, add) => {
    if (!edit || a === b) return;
    edit({
      ...flow,
      tasks: flow.tasks.map((t) =>
        t.id !== b
          ? t
          : {
              ...t,
              depends_on: add
                ? Array.from(new Set([...(t.depends_on || []), a]))
                : t.depends_on.filter((i) => i !== a),
            },
      ),
    });
  };
  return (
    <ReactFlow
      nodes={nodes}
      edges={edges}
      nodeTypes={types}
      fitView
      fitViewOptions={{ padding: 0.16, maxZoom: 1.05 }}
      minZoom={0.08}
      maxZoom={1.7}
      colorMode="dark"
      nodesDraggable={!!edit}
      nodesConnectable={!!edit}
      deleteKeyCode={null}
      onNodeClick={(_, n) => choose(n.id)}
      onConnect={(c) => link(c.source, c.target, true)}
      onEdgeClick={(_, e) => link(e.source, e.target, false)}
      onNodesChange={(changes) => {
        if (!edit || !changes.some((c) => c.type === "position")) return;
        let p = { ...positions };
        for (let c of changes) {
          if (c.type === "position" && c.position) p[c.id] = c.position;
        }
        move(p);
      }}
      onNodeDragStop={(_, n) =>
        edit({
          ...flow,
          tasks: flow.tasks.map((t) =>
            t.id === n.id ? { ...t, ...n.position } : t,
          ),
        })
      }
    >
      <Background color="#41454f" gap={19} size={1.1} />
      <Controls showInteractive={false} />
    </ReactFlow>
  );
}
export function Graph(props: any) {
  return (
    <div className="canvas">
      <ReactFlowProvider>
        <GraphInner {...props} />
      </ReactFlowProvider>
    </div>
  );
}
const kinds = ["echo", "sum", "stats", "sleep", "merge", "flaky", "fail"];
export function Builder({ initial, request, start, notify, back }) {
  const [flow, set] = useState<Row>(initial),
    [sel, select] = useState(flow.tasks[0].id),
    [source, code] = useState(""),
    [yaml, toggle] = useState(false),
    [version, reset] = useState(0),
    [err, error] = useState("");
  const t = flow.tasks.find((x) => x.id === sel);
  function patch(field, value) {
    set({
      ...flow,
      tasks: flow.tasks.map((d) =>
        d.id === sel ? { ...d, [field]: value } : d,
      ),
    });
  }
  function rename(name) {
    if (!name || flow.tasks.some((x) => x.id === name)) return;
    set({
      ...flow,
      tasks: flow.tasks.map((d) => ({
        ...d,
        id: d.id === sel ? name : d.id,
        depends_on: d.depends_on?.map((a) => (a === sel ? name : a)),
        when: d.when?.task === sel ? { ...d.when, task: name } : d.when,
      })),
    });
    select(name);
  }
  function add() {
    let n = flow.tasks.length + 1;
    while (flow.tasks.some((t) => t.id === "task_" + n)) n++;
    let id = "task_" + n;
    set({
      ...flow,
      tasks: [
        ...flow.tasks,
        {
          id,
          kind: "echo",
          pool: "cpu",
          input: "Hello",
          depends_on: [sel],
          retries: 1,
        },
      ],
    });
    select(id);
    reset(version + 1);
  }
  function remove() {
    let tasks = flow.tasks
      .filter((d) => d.id !== sel)
      .map((d) => ({
        ...d,
        depends_on: d.depends_on?.filter((a) => a !== sel),
        when: d.when?.task === sel ? undefined : d.when,
      }));
    set({ ...flow, tasks });
    select(tasks[0].id);
    error("");
  }
  function read() {
    let doc = yaml ? YAML.parse(source) : flow;
    if (
      !Array.isArray(doc?.tasks) ||
      !doc.tasks.length ||
      doc.tasks.some(
        (d) =>
          typeof d?.id !== "string" ||
          typeof d.kind !== "string" ||
          (d.depends_on && !Array.isArray(d.depends_on)),
      )
    )
      throw Error("Check workflow tasks, kinds and dependencies");
    return doc;
  }
  function act(fn) {
    try {
      if (err) throw Error(err);
      fn(read());
    } catch (e: any) {
      notify(e.message, true);
    }
  }
  return (
    <>
      <div className="toolbar">
        <input
          aria-label="Workflow name"
          value={flow.name}
          disabled={yaml}
          onChange={(e) => set({ ...flow, name: e.target.value })}
        />
        <button
          onClick={() =>
            act((doc) => {
              if (yaml) {
                set(doc);
                select(doc.tasks[0].id);
                reset(version + 1);
              } else code(YAML.stringify(flow));
              toggle(!yaml);
            })
          }
        >
          <Code2 />
          {yaml ? "Canvas" : "YAML"}
        </button>
        <button disabled={yaml || !!err} onClick={add}>
          <Plus />
          Add task
        </button>
        <button onClick={() => act((doc) => start({ flow: doc }))}>
          <Play />
          Test run
        </button>
        <button
          className="primary"
          onClick={() =>
            act((doc) =>
              request("flows", doc).then((r) => {
                if (r) {
                  notify("Published " + r.name + " v" + r.version);
                  back();
                }
              }),
            )
          }
        >
          <Save />
          Publish
        </button>
      </div>
      {yaml ? (
        <textarea
          className="yaml"
          aria-label="Workflow YAML"
          value={source}
          onChange={(e) => code(e.target.value)}
        />
      ) : (
        <div className="builder">
          <section>
            <Head>Workflow canvas</Head>
            <Graph
              key={version}
              flow={flow}
              edit={set}
              selected={sel}
              choose={(id) => {
                if (!err) select(id);
              }}
            />
            <p className="hint">
              Drag between ports to connect tasks. Click a line to remove it.
            </p>
          </section>
          <section className="fields" key={sel}>
            <div className="row">
              <h3>Task settings</h3>
              <button
                aria-label="Delete task"
                disabled={flow.tasks.length < 2}
                onClick={remove}
              >
                <Trash2 />
              </button>
            </div>
            <label>
              Task ID
              <input
                defaultValue={sel}
                onBlur={(e) => rename(e.target.value)}
              />
            </label>
            <div className="pair">
              <label>
                Handler
                <input
                  list="handlers"
                  value={t.kind}
                  onChange={(e) => patch("kind", e.target.value)}
                />
                <datalist id="handlers">
                  {kinds.map((k) => (
                    <option key={k}>{k}</option>
                  ))}
                </datalist>
              </label>
              <label>
                Pool
                <input
                  value={t.pool || ""}
                  placeholder="cpu"
                  onChange={(e) => patch("pool", e.target.value)}
                />
              </label>
            </div>
            <label>
              Input · JSON
              <textarea
                rows={5}
                defaultValue={JSON.stringify(t.input ?? null, null, 2)}
                onChange={(e) => {
                  try {
                    patch("input", JSON.parse(e.target.value));
                    error("");
                  } catch {
                    error("Input must be valid JSON");
                  }
                }}
              />
            </label>
            {err && <span className="danger">{err}</span>}
            <div className="pair">
              {["retries", "priority", "timeout"].map((k) => (
                <label key={k}>
                  {k === "timeout" ? "Timeout (s)" : k}
                  <input
                    type="number"
                    min="0"
                    value={t[k] ?? (k === "timeout" ? 60 : 0)}
                    onChange={(e) => patch(k, +e.target.value)}
                  />
                </label>
              ))}
              <label>
                Interval (s)
                <input
                  title="Schedule the whole workflow. 0 disables scheduling."
                  type="number"
                  min="0"
                  value={flow.every_seconds || 0}
                  onChange={(e) =>
                    set({ ...flow, every_seconds: +e.target.value })
                  }
                />
              </label>
            </div>
            <small>
              Interval schedules the full workflow. Use 0 for manual runs. Edit
              YAML for branch conditions.
            </small>
          </section>
        </div>
      )}
    </>
  );
}
