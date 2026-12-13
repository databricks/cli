// Bundle canvas. Draws the bundle embedded in this page: resources in lanes by product area, references
// between them as arrows, and an inspector for whatever is selected. Plain JavaScript, no dependencies.
//
// The input is the element #bundle-data: { command, cli_version, bundle, plan? }, where bundle is the output of
// "bundle summary --output json --include-locations --include-references", and plan holds, for each entry of the
// deployment plan, its action and the fields that change.
(() => {
  'use strict';

  const DATA = JSON.parse(document.getElementById('bundle-data').textContent);
  const CFG = DATA.bundle || {};
  const REFS = CFG.__references || {};
  const EXPR = REFS.expressions || {};
  const LOCS = CFG.__locations || { files: [], locations: {} };
  const PLAN = DATA.plan && DATA.plan.plan ? DATA.plan.plan : null;

  const $ = (selector, root = document) => root.querySelector(selector);
  const $$ = (selector, root = document) => [...root.querySelectorAll(selector)];
  const esc = (value) =>
    String(value).replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[c]);
  const clamp = (value, lo, hi) => Math.min(hi, Math.max(lo, value));
  // The color of whatever is in focus. The same value as --accent in the styles.
  const ACCENT = '#2b65c7';

  // ---------------------------------------------------------------- product areas and resource types
  // Top lanes stand side by side; bottom lanes hold what the others run on and sit underneath.
  const LANES = {
    data: { label: 'Data', sub: 'Unity Catalog', color: '#2a78d6', row: 'top' },
    lakeflow: { label: 'Lakeflow', sub: 'Jobs & Pipelines', color: '#eb6834', row: 'top' },
    ml: { label: 'AI / ML', sub: 'Models & Serving', color: '#1baf7a', row: 'top' },
    analytics: { label: 'Analytics', sub: 'SQL & BI', color: '#eda100', row: 'top' },
    apps: { label: 'Apps', sub: 'Databricks Apps', color: '#e87ba4', row: 'top' },
    compute: { label: 'Compute', sub: '', color: '#6250d6', row: 'bottom' },
    security: { label: 'Security', sub: '', color: '#7a8794', row: 'bottom' },
    other: { label: 'Other', sub: '', color: '#7a8794', row: 'bottom' },
  };

  // Keyed by the name of the resource type under "resources". The order is the default order within a lane.
  const TYPES = {
    catalogs: { label: 'Catalog', lane: 'data' },
    external_locations: { label: 'External location', lane: 'data' },
    schemas: { label: 'Schema', lane: 'data' },
    volumes: { label: 'Volume', lane: 'data' },
    quality_monitors: { label: 'Quality monitor', lane: 'data' },
    data_quality_monitors: { label: 'Data quality monitor', lane: 'data' },
    database_instances: { label: 'Database instance', lane: 'data' },
    database_catalogs: { label: 'Database catalog', lane: 'data' },
    synced_database_tables: { label: 'Synced table', lane: 'data' },
    postgres_projects: { label: 'Postgres project', lane: 'data' },
    postgres_branches: { label: 'Postgres branch', lane: 'data' },
    postgres_endpoints: { label: 'Postgres endpoint', lane: 'data' },
    postgres_databases: { label: 'Postgres database', lane: 'data' },
    postgres_roles: { label: 'Postgres role', lane: 'data' },
    postgres_catalogs: { label: 'Postgres catalog', lane: 'data' },
    postgres_synced_tables: { label: 'Postgres synced table', lane: 'data' },
    postgres_snapshot_schedules: { label: 'Snapshot schedule', lane: 'data' },
    postgres_data_apis: { label: 'Postgres data API', lane: 'data' },
    pipelines: { label: 'Pipeline', lane: 'lakeflow' },
    jobs: { label: 'Job', lane: 'lakeflow' },
    job_runs: { label: 'Job run', lane: 'lakeflow' },
    experiments: { label: 'Experiment', lane: 'ml' },
    registered_models: { label: 'Registered model', lane: 'ml' },
    models: { label: 'Model', lane: 'ml' },
    model_serving_endpoints: { label: 'Serving endpoint', lane: 'ml' },
    features: { label: 'Feature', lane: 'ml' },
    feature_specs: { label: 'Feature spec', lane: 'ml' },
    materialization_sets: { label: 'Materialization set', lane: 'ml' },
    vector_search_endpoints: { label: 'Vector search endpoint', lane: 'ml' },
    vector_search_indexes: { label: 'Vector search index', lane: 'ml' },
    model_services: { label: 'Model service', lane: 'ml' },
    mcp_services: { label: 'MCP service', lane: 'ml' },
    model_provider_services: { label: 'Model provider service', lane: 'ml' },
    dashboards: { label: 'Dashboard', lane: 'analytics' },
    alerts: { label: 'Alert', lane: 'analytics' },
    genie_spaces: { label: 'Genie space', lane: 'analytics' },
    genie_agents: { label: 'Genie agent', lane: 'analytics' },
    apps: { label: 'App', lane: 'apps' },
    sql_warehouses: { label: 'SQL warehouse', lane: 'compute' },
    clusters: { label: 'Cluster', lane: 'compute' },
    cluster_policies: { label: 'Cluster policy', lane: 'compute' },
    instance_pools: { label: 'Instance pool', lane: 'compute' },
    secret_scopes: { label: 'Secret scope', lane: 'security' },
    secrets: { label: 'Secret', lane: 'security' },
  };
  const TYPE_ORDER = Object.keys(TYPES);
  const typeOf = (type) => {
    if (TYPES[type]) return TYPES[type];
    const words = type.replace(/_/g, ' ').replace(/s$/, '');
    return { label: words.charAt(0).toUpperCase() + words.slice(1), lane: 'other' };
  };

  // ---------------------------------------------------------------- paths
  // A path is written as in the CLI's output: "resources.jobs.etl.tasks[0].run_job_task.job_id".
  function tokens(path) {
    const out = [];
    for (const part of path.split('.')) {
      const m = part.match(/^([^[]*)((?:\[\d+\])*)$/);
      if (!m) {
        out.push(part);
        continue;
      }
      if (m[1] !== '') out.push(m[1]);
      for (const index of m[2].match(/\d+/g) || []) out.push(Number(index));
    }
    return out;
  }
  const valueAt = (root, toks) => toks.reduce((value, tok) => (value === null || value === undefined ? undefined : value[tok]), root);
  const join = (path, key) => (typeof key === 'number' ? `${path}[${key}]` : path ? `${path}.${key}` : key);

  // Splits a path into the resource it belongs to and the field below it.
  function resourceOf(path) {
    const m = path.match(/^resources\.([^.[]+)\.([^.[]+)\.?(.*)$/);
    return m ? { id: `${m[1]}.${m[2]}`, field: m[3] } : null;
  }

  // The name a list item goes by, so "tasks[0]" can be shown as "tasks[ingest]".
  const itemName = (item) => {
    if (!item || typeof item !== 'object') return undefined;
    for (const key of ['task_key', 'job_cluster_key', 'name', 'key']) if (typeof item[key] === 'string') return item[key];
    return undefined;
  };
  function prettyField(value, field) {
    let out = '';
    let at = value;
    for (const tok of tokens(field)) {
      at = at === null || at === undefined ? undefined : at[tok];
      if (typeof tok === 'number') out += `[${itemName(at) || tok}]`;
      else out += out ? `.${tok}` : tok;
    }
    return out;
  }
  // Short name of a field for a tag: its last segment, or the one before when the last says nothing.
  const lastField = (field) => {
    const segments = field.split('.');
    const last = segments[segments.length - 1];
    return segments.length > 1 && ['default', 'value'].includes(last) ? segments[segments.length - 2] : last;
  };

  // Where a path is defined, as "file:line". A value set in several places (a target override) has several.
  function definedAt(path) {
    const entries = LOCS.locations ? LOCS.locations[path] : null;
    if (!entries || !entries.length) return [];
    return entries.map(([file, line]) => `${LOCS.files[file]}:${line}`);
  }

  // ---------------------------------------------------------------- nodes
  const nodes = [];
  const byId = {};
  for (const [type, group] of Object.entries(CFG.resources || {})) {
    // Types the CLI keeps for itself are not part of what the user wrote.
    if (type.startsWith('internal_') || !group || typeof group !== 'object') continue;
    for (const [key, value] of Object.entries(group)) {
      const kind = typeOf(type);
      const node = {
        id: `${type}.${key}`,
        path: `resources.${type}.${key}`,
        type,
        key,
        value: value || {},
        kind,
        lane: kind.lane,
        parent: null,
        children: [],
        vars: {},
        index: nodes.length,
      };
      nodes.push(node);
      byId[node.id] = node;
    }
  }
  nodes.sort((a, b) => {
    const [ta, tb] = [TYPE_ORDER.indexOf(a.type), TYPE_ORDER.indexOf(b.type)];
    return (ta < 0 ? 999 : ta) - (tb < 0 ? 999 : tb) || a.index - b.index;
  });

  const displayName = (node) => {
    const v = node.value;
    for (const key of ['name', 'display_name', 'cluster_name', 'title']) if (typeof v[key] === 'string' && v[key]) return v[key];
    return node.key;
  };
  function subtitle(node) {
    const v = node.value;
    let extra = '';
    if (node.type === 'jobs' && Array.isArray(v.tasks)) extra = `${v.tasks.length} task${v.tasks.length === 1 ? '' : 's'}`;
    if (node.type === 'apps' && Array.isArray(v.resources)) extra = `${v.resources.length} binding${v.resources.length === 1 ? '' : 's'}`;
    return node.kind.label + (extra ? ` · ${extra}` : '');
  }

  // ---------------------------------------------------------------- arrows and their verbs
  // What an arrow says, by the type of the resource that holds the reference and the field it is in.
  // The first matching row wins. A function gets the node and the field's tokens.
  function appVerb(node, toks) {
    const kind = toks[2];
    const binding = valueAt(node.value, toks.slice(0, 3)) || {};
    const permission = String(binding.permission || '').toUpperCase();
    switch (kind) {
      case 'sql_warehouse':
        return 'queries';
      case 'serving_endpoint':
      case 'app':
        return 'calls';
      case 'secret':
        return /WRITE|MANAGE/.test(permission) ? 'writes' : 'reads';
      case 'job':
        return permission === 'CAN_VIEW' ? 'views' : 'triggers';
      case 'experiment':
        return permission === 'CAN_READ' ? 'reads' : 'logs to';
      case 'genie_space':
        return 'asks';
      case 'uc_securable':
        if (/WRITE|MODIFY/.test(permission)) return 'writes';
        if (permission === 'EXECUTE') return 'executes';
        return /^USE/.test(permission) ? 'uses' : 'reads';
      case 'database':
      case 'postgres':
        return 'connects to';
      default:
        return null;
    }
  }
  const VERBS = [
    [null, /^lifecycle\.depends_on/, 'deploys after'],
    [null, /^(permissions|grants)\[\]\./, 'grants access to'],
    [['jobs'], /pipeline_task\.pipeline_id$/, 'runs'],
    [['jobs'], /run_job_task\.job_id$/, 'triggers'],
    [['jobs'], /dashboard_task\.dashboard_id$/, 'refreshes'],
    [['jobs'], /alert_task\.alert_id$/, 'evaluates'],
    [['jobs'], /existing_cluster_id$/, 'runs on'],
    [['jobs'], /^trigger\.job_completion\./, 'runs after'],
    [['jobs'], /^trigger\.(table_update|model)\./, 'watches'],
    [['jobs'], /(mlflow_experiment_name|ai_runtime_task\.experiment)$/, 'logs to'],
    [['jobs'], /dbt_task\.(catalog|schema)$/, 'writes to'],
    [['job_runs'], /^job_id$/, 'runs'],
    [null, /warehouse_id$/, 'runs on'],
    [null, /policy_id$/, 'uses'],
    [null, /instance_pool_id$/, 'draws from'],
    [['pipelines'], /^(catalog|schema|target)$/, 'writes to'],
    [['pipelines'], /destination_(catalog|schema)$/, 'writes to'],
    [['pipelines'], /ingestion_gateway_id$/, 'ingests through'],
    [['pipelines'], /^event_log\./, 'logs to'],
    [['dashboards'], /^dataset_(catalog|schema)$/, 'reads'],
    [['genie_agents'], /^definition\.resources\./, 'reads'],
    [['model_serving_endpoints'], /(entity_name|model_name)$/, 'serves'],
    [['model_serving_endpoints'], /(inference_table_config|auto_capture_config)\./, 'logs to'],
    [['model_services'], /model_serving_endpoint$/, 'routes to'],
    [['model_services', 'mcp_services', 'model_provider_services'], /^parent$/, 'in'],
    [['model_provider_services'], /secret_reference\.name$/, 'authenticates with'],
    [['apps'], /^resources\[\]\./, appVerb],
    [['schemas', 'volumes', 'registered_models', 'secrets'], /^(catalog_name|schema_name|scope|scope_name)$/, 'in'],
    [['vector_search_indexes', 'features', 'feature_specs'], /^(name|full_name)$/, 'in'],
    [['vector_search_indexes'], /^endpoint_name$/, 'served by'],
    [['vector_search_indexes'], /source_table$/, 'syncs from'],
    [['vector_search_indexes'], /embedding_model_endpoint_name$/, 'embeds with'],
    [['quality_monitors'], /^table_name$/, 'monitors'],
    [['quality_monitors'], /^output_schema_name$/, 'writes to'],
    [['data_quality_monitors'], /^object_id$/, 'monitors'],
    [['materialization_sets'], /feature_name$/, 'materializes'],
    [['materialization_sets'], /store_config\.(catalog|schema)_name$/, 'writes to'],
    [['database_catalogs'], /^database_instance_name$/, 'in'],
    [['synced_database_tables'], /^database_instance_name$/, 'syncs to'],
    [null, /^parent$/, 'in'],
    [null, /^branch$/, 'on'],
    [['postgres_databases'], /^role$/, 'owned by'],
  ];
  // Fields that hold free text or arbitrary key-value pairs: a reference there says nothing about its purpose.
  const FREE_FORM = /(^|\.)(parameters|named_parameters|base_parameters|env|tags|custom_tags|configuration|spark_conf|spark_env_vars|name|display_name|description|comment|query_text)(\.|\[|$)/;

  function verbFor(node, field) {
    const pattern = field.replace(/\[\d+\]/g, '[]');
    for (const [types, re, verb] of VERBS) {
      if (types && !types.includes(node.type)) continue;
      if (!re.test(pattern)) continue;
      const found = typeof verb === 'function' ? verb(node, tokens(field)) : verb;
      if (found) return { verb: found, generic: false };
    }
    return { verb: FREE_FORM.test(pattern) ? 'references' : 'uses', generic: true };
  }

  const edges = [];
  const edgeById = {};
  for (const [target, paths] of Object.entries(REFS.resources || {})) {
    const to = resourceOf(target);
    if (!to || !byId[to.id]) continue;
    for (const path of paths) {
      const from = resourceOf(path);
      // A reference from outside the resources (a variable, say) is not an arrow between two resources.
      if (!from || !byId[from.id] || from.id === to.id) continue;
      const node = byId[from.id];
      const id = `${from.id}>${to.id}`;
      let edge = edgeById[id];
      if (!edge) {
        edge = { id, from: from.id, to: to.id, uses: [], verb: '', nested: false };
        edgeById[id] = edge;
        edges.push(edge);
      }
      edge.uses.push({ field: prettyField(node.value, from.field), expr: EXPR[path] || '', ...verbFor(node, from.field) });
    }
  }
  for (const edge of edges) {
    edge.uses.sort((a, b) => a.generic - b.generic || a.field.localeCompare(b.field));
    edge.verb = edge.uses[0].verb;
  }

  // A resource that is "in" another one of the same lane is drawn nested under it instead of with an arrow.
  for (const node of nodes) {
    const holders = edges.filter((edge) => edge.from === node.id && edge.verb === 'in' && byId[edge.to].lane === node.lane);
    if (!holders.length) continue;
    // Of a schema and its catalog, the schema is the closer one: it is itself in the other.
    const closest = holders.find((edge) => holders.some((other) => other !== edge && edgeById[`${edge.to}>${other.to}`])) || holders[0];
    node.parent = closest.to;
  }
  for (const node of nodes) {
    // A loop of "in" references cannot be nested.
    const seen = new Set([node.id]);
    for (let up = node.parent; up; up = byId[up].parent) {
      if (seen.has(up)) {
        node.parent = null;
        break;
      }
      seen.add(up);
    }
  }
  for (const node of nodes) if (node.parent) byId[node.parent].children.push(node);
  for (const edge of edges) edge.nested = byId[edge.from].parent === edge.to;

  // ---------------------------------------------------------------- variables
  const variables = Object.entries(CFG.variables || {}).map(([name, def]) => ({ name, def: def || {}, uses: [], feeds: [] }));
  const varByName = Object.fromEntries(variables.map((v) => [v.name, v]));
  for (const v of variables) {
    for (const path of (REFS.variables || {})[v.name] || []) {
      const res = resourceOf(path);
      if (res && byId[res.id]) {
        const field = prettyField(byId[res.id].value, res.field);
        v.uses.push({ id: res.id, field });
        (byId[res.id].vars[v.name] = byId[res.id].vars[v.name] || []).push(field);
        continue;
      }
      const other = path.match(/^variables\.([^.[]+)/);
      if (other && varByName[other[1]] && other[1] !== v.name && !v.feeds.includes(other[1])) v.feeds.push(other[1]);
    }
  }
  const varValue = (v) => (v.def.value !== undefined ? v.def.value : v.def.default);
  const show = (value) => (value === undefined ? '' : typeof value === 'string' ? value : JSON.stringify(value));
  // Every resource a variable reaches: directly, or through another variable it is part of.
  function varTouches(name, seen = new Set()) {
    const touches = {};
    if (seen.has(name) || !varByName[name]) return touches;
    seen.add(name);
    const v = varByName[name];
    for (const use of v.uses) {
      if (touches[use.id]) touches[use.id].more += 1;
      else touches[use.id] = { label: lastField(use.field), more: 0 };
    }
    for (const other of v.feeds) {
      for (const [id, touch] of Object.entries(varTouches(other, seen))) {
        if (!touches[id]) touches[id] = { label: touch.via ? touch.label : `via ${other}`, more: 0, via: true };
      }
    }
    return touches;
  }

  // ---------------------------------------------------------------- planned changes
  const ACTIONS = {
    create: { label: 'create', text: 'Will be created' },
    update: { label: 'update', text: 'Will be updated' },
    recreate: { label: 'recreate', text: 'Will be deleted and created again' },
    delete: { label: 'delete', text: 'Will be deleted' },
  };
  const RANK = { skip: 0, update: 1, create: 2, recreate: 3, delete: 4 };
  const plans = {};
  const planDeletes = [];
  if (PLAN) {
    for (const node of nodes) plans[node.id] = { action: 'skip', changes: [] };
    for (const [key, entry] of Object.entries(PLAN)) {
      const m = key.match(/^resources\.([^.[]+)\.([^.[]+)(?:\.(.+))?$/);
      if (!m || !entry) continue;
      const [id, part] = [`${m[1]}.${m[2]}`, m[3]];
      // An entry that only touches the state changes nothing in the workspace.
      let action = entry.state_only || entry.gone ? 'skip' : entry.action || 'skip';
      if (action === 'update_id' || action === 'resize') action = 'update';
      if (!(action in RANK)) action = 'skip';
      if (!plans[id]) {
        if (action === 'delete' && !part) planDeletes.push(id);
        continue;
      }
      // Permissions and grants are planned on their own, but belong to their resource on the canvas.
      if (part && action !== 'skip') action = 'update';
      if (RANK[action] > RANK[plans[id].action]) plans[id].action = action;
      for (const [field, change] of Object.entries(entry.changes || {})) {
        if (!change || !change.action || change.action === 'skip') continue;
        plans[id].changes.push({ field: part ? `${part}.${field}` : field, old: change.old !== undefined ? change.old : change.remote, new: change.new });
      }
    }
    for (const plan of Object.values(plans)) plan.changes.sort((a, b) => a.field.localeCompare(b.field));
  }

  // ---------------------------------------------------------------- state
  // State can be preset from the URL (?lens=variables&sel=var:catalog, ?sel=res:jobs.etl&tab=json), so every view is linkable.
  const params = new URLSearchParams(window.location.search);
  const parseSel = (text) => {
    const [kind, ...rest] = (text || '').split(':');
    return rest.length ? { kind, id: rest.join(':') } : null;
  };
  const LENSES = [
    ['structure', 'Structure'],
    ['variables', 'Variables'],
    ['changes', 'Changes'],
  ];
  const state = {
    lens: params.get('lens') || (PLAN ? 'changes' : 'structure'),
    sel: parseSel(params.get('sel')),
    hover: null,
    tab: params.get('tab') || 'overview',
    query: params.get('q') || '',
    zoom: 1,
    pan: { x: 0, y: 0 },
    userView: false,
  };
  if (!LENSES.some(([id]) => id === state.lens) || (state.lens === 'changes' && !PLAN)) state.lens = 'structure';

  // ---------------------------------------------------------------- layout
  // All nodes sit on one grid of columns. Between two columns is a gutter, between two rows a corridor;
  // arrows run in those, so they never pass under a node.
  const NODE = { w: 178, h: 56 };
  const GUTTER = 64;
  const PITCH = 90;
  const INDENT = 12;
  const MARGIN = 40;
  const TOP = 58;
  const LANE = { pad: 9, head: 36, foot: 12 };
  const CHANNEL = 64;
  const MAX_ROWS = 8;

  let L = null;

  function layout() {
    const inLane = {};
    for (const id of Object.keys(LANES)) inLane[id] = [];
    for (const node of nodes) inLane[node.lane].push(node);
    const top = Object.keys(LANES).filter((id) => LANES[id].row === 'top' && inLane[id].length);
    const bottom = Object.keys(LANES).filter((id) => LANES[id].row === 'bottom' && inLane[id].length);

    // A unit is a resource with everything nested in it; units are what gets ordered.
    const flatten = (node, depth, out) => {
      node.depth = Math.min(depth, 3);
      out.push(node);
      for (const child of node.children) flatten(child, depth + 1, out);
      return out;
    };
    const units = {};
    for (const id of [...top, ...bottom]) units[id] = inLane[id].filter((node) => !node.parent).map((node) => flatten(node, 0, []));

    // Order the units of each top lane so that arrows to the neighboring lanes run level: a few sweeps of
    // sorting every unit by the average row of what it is connected to.
    const rowOf = {};
    const number = (id) => units[id].flat().forEach((node, i) => (rowOf[node.id] = i));
    top.forEach(number);
    const linked = {};
    for (const edge of edges) {
      if (edge.nested) continue;
      (linked[edge.from] = linked[edge.from] || []).push(edge.to);
      (linked[edge.to] = linked[edge.to] || []).push(edge.from);
    }
    for (let sweep = 0; sweep < 4; sweep += 1) {
      for (const id of sweep % 2 ? [...top].reverse() : top) {
        const weight = new Map();
        for (const unit of units[id]) {
          const rows = [];
          for (const node of unit) {
            for (const other of linked[node.id] || []) {
              if (byId[other].lane !== id && rowOf[other] !== undefined) rows.push(rowOf[other] - (rowOf[node.id] - rowOf[unit[0].id]));
            }
          }
          weight.set(unit, rows.length ? rows.reduce((a, b) => a + b, 0) / rows.length : rowOf[unit[0].id]);
        }
        units[id] = [...units[id]].sort((a, b) => weight.get(a) - weight.get(b));
        number(id);
      }
    }

    const rects = {};
    const lanes = [];
    const columns = [];
    const guides = [];
    const corridors = [];
    const columnX = (c) => MARGIN + c * (NODE.w + GUTTER);
    const place = (node, column, y) => {
      const dx = node.depth * INDENT;
      rects[node.id] = { x: columnX(column) + dx, y, w: NODE.w - dx, h: NODE.h, column };
    };
    const guide = (node) => {
      const [p, c] = [rects[node.parent], rects[node.id]];
      if (node.parent && p.column === c.column && c.y > p.y) guides.push(`M${p.x + 6},${p.y + p.h}V${c.y + c.h / 2}H${c.x}`);
    };

    // Top lanes: one column each, or several when a lane holds more than fits in one.
    let column = 0;
    let rows = 0;
    const spans = [];
    for (const id of top) {
      const flat = units[id].flat();
      const count = Math.ceil(flat.length / MAX_ROWS);
      const perColumn = Math.ceil(flat.length / count);
      flat.forEach((node, i) => place(node, column + Math.floor(i / perColumn), TOP + LANE.head + (i % perColumn) * PITCH));
      flat.forEach(guide);
      rows = Math.max(rows, perColumn);
      spans.push({ id, column, count });
      column += count;
    }
    const topHeight = LANE.head + rows * PITCH - (PITCH - NODE.h) + LANE.foot;
    for (const span of spans) {
      lanes.push({ id: span.id, x: columnX(span.column) - LANE.pad, y: TOP, w: span.count * NODE.w + (span.count - 1) * GUTTER + 2 * LANE.pad, h: topHeight });
    }
    for (let r = 1; r < rows; r += 1) corridors.push({ y: TOP + LANE.head + r * PITCH - (PITCH - NODE.h) / 2, spread: 11 });
    let width = column;
    let bottomY = TOP;
    if (top.length) {
      // The wide corridor between the top and the bottom lanes.
      corridors.push({ y: TOP + topHeight + CHANNEL / 2, spread: CHANNEL / 2 - 10 });
      bottomY = TOP + topHeight + CHANNEL;
    }

    // Bottom lanes: side by side on the same columns, sharing the width of the top lanes. Within a lane,
    // what is used from the left comes first.
    for (const id of bottom) {
      const weight = new Map();
      for (const unit of units[id]) {
        const at = unit.flatMap((node) => (linked[node.id] || []).filter((other) => rects[other]).map((other) => rects[other].column));
        weight.set(unit, at.length ? at.reduce((a, b) => a + b, 0) / at.length : Infinity);
      }
      units[id] = [...units[id]].sort((a, b) => weight.get(a) - weight.get(b));
    }
    const total = bottom.reduce((sum, id) => sum + inLane[id].length, 0);
    const available = Math.max(column, bottom.length, 3);
    column = 0;
    let bottomHeight = 0;
    const bottomSpans = [];
    for (const id of bottom) {
      const flat = units[id].flat();
      const perRow = total <= available ? flat.length : clamp(Math.round((available * flat.length) / total), 1, flat.length);
      flat.forEach((node, i) => {
        node.depth = 0;
        place(node, column + (i % perRow), bottomY + LANE.head + Math.floor(i / perRow) * PITCH);
      });
      const laneRows = Math.ceil(flat.length / perRow);
      bottomHeight = Math.max(bottomHeight, LANE.head + laneRows * PITCH - (PITCH - NODE.h) + LANE.foot);
      bottomSpans.push({ id, column, count: perRow, rows: laneRows });
      column += perRow;
    }
    for (const span of bottomSpans) {
      lanes.push({ id: span.id, x: columnX(span.column) - LANE.pad, y: bottomY, w: span.count * NODE.w + (span.count - 1) * GUTTER + 2 * LANE.pad, h: bottomHeight });
      for (let r = 1; r < span.rows; r += 1) corridors.push({ y: bottomY + LANE.head + r * PITCH - (PITCH - NODE.h) / 2, spread: 11 });
    }
    width = Math.max(width, column);
    for (let c = 0; c < width; c += 1) columns.push(columnX(c));
    const height = (bottom.length ? bottomY + bottomHeight : TOP + topHeight) + 28;
    // Below everything there is always room.
    corridors.push({ y: height - 14, spread: 8 });

    return {
      w: MARGIN * 2 + width * NODE.w + Math.max(0, width - 1) * GUTTER,
      h: height,
      lanes,
      rects,
      guides,
      columns,
      corridors,
      railOver: 0,
    };
  }

  // ---------------------------------------------------------------- arrow routing
  // An arrow leaves a node through its left or right side, runs down a gutter, if needed along a corridor to
  // another gutter, and enters the other node from the side. Lines that share a side, a gutter or a corridor
  // are spread out next to each other.
  function routeEdges(drawn) {
    const { rects, columns, corridors } = L;
    const all = Object.values(rects);
    const last = columns.length - 1;
    // Gutter g lies to the right of column g; gutter -1 to the left of the first column.
    const gutterX = (g) => (g < 0 ? columns[0] - GUTTER / 2 : columns[g] + NODE.w + GUTTER / 2);
    // A slot is one line's place among the lines that share a side, a gutter or a corridor. Lines with the
    // same name share a slot, which is how arrows into one resource merge into a trunk.
    const slots = {};
    const slot = (key, name, order, step, spread, shift = 0) => {
      const group = (slots[key] = slots[key] || { step, spread, shift, items: [], named: {} });
      if (!group.named[name]) {
        group.named[name] = { order, off: 0 };
        group.items.push(group.named[name]);
      }
      return group.named[name];
    };
    // A side has one point where arrows arrive and one where they leave. Facing sides of neighboring columns
    // are shifted against each other, so their lines never run into one another.
    const port = (id, side, way) => slot(`port:${id}:${side}`, way, way === 'in' ? 0 : 1, 12, 6, rects[id].column % 2 ? 4 : -4);
    // Trunks belonging to the column on the left of a gutter stay on its left, and likewise on the right.
    const gutter = (g, name, r) => slot(`gutter:${g}`, name, (r.column > g ? 1e6 : 0) + r.y, 9, GUTTER / 2 - 10);
    const sideX = (r, side) => (side === 'left' ? r.x : r.x + r.w);
    const load = {};
    // Whether a horizontal line at y is clear of nodes in the columns strictly between two columns.
    const clear = (y, c1, c2) => !all.some((r) => r.column > Math.min(c1, c2) && r.column < Math.max(c1, c2) && Math.abs(r.y + r.h / 2 - y) < r.h / 2 + 8);

    const plans = [];
    for (const edge of drawn) {
      const [a, b] = [rects[edge.from], rects[edge.to]];
      const [ay, by] = [a.y + a.h / 2, b.y + b.h / 2];
      const between = all.some((r) => r.column === a.column && r.y > Math.min(a.y, b.y) && r.y < Math.max(a.y, b.y));
      if (a.column === b.column && !between) {
        // Neighbors in one column: a straight line down or up.
        const x = (Math.max(a.x, b.x) + Math.min(a.x + a.w, b.x + b.w)) / 2;
        const down = b.y > a.y;
        const s = slot(`v:${a.column}:${Math.min(a.y, b.y)}`, edge.id, edge.id, 14, 60);
        plans.push({ edge, points: [[x, down ? a.y + a.h : a.y, s], [x, down ? b.y : b.y + b.h, s]] });
        continue;
      }
      let ga;
      let gb;
      if (a.column === b.column) {
        ga = gb = a.column === last && last > 0 ? a.column - 1 : a.column;
      } else if (a.column < b.column) {
        [ga, gb] = [a.column, b.column - 1];
      } else {
        [ga, gb] = [a.column - 1, b.column];
      }
      const sa = ga >= a.column ? 'right' : 'left';
      const sb = gb >= b.column ? 'right' : 'left';
      const [pa, pb] = [port(edge.from, sa, 'out'), port(edge.to, sb, 'in')];
      const start = [sideX(a, sa), ay, null, pa];
      const end = [sideX(b, sb), by, null, pb];
      // The trunk that collects everything arriving at b from this side, and the one that fans out from a.
      const into = (g) => gutter(g, `in:${edge.to}:${sb}`, b);
      const outOf = (g) => gutter(g, `out:${edge.from}:${sa}`, a);
      let points;
      if (ga === gb) {
        const s = into(ga);
        points = [start, [gutterX(ga), ay, s, pa], [gutterX(ga), by, s, pb], end];
      } else if (clear(ay, a.column, b.column)) {
        const s = into(gb);
        points = [start, [gutterX(gb), ay, s, pa], [gutterX(gb), by, s, pb], end];
      } else if (clear(by, a.column, b.column)) {
        const s = outOf(ga);
        points = [start, [gutterX(ga), ay, s, pa], [gutterX(ga), by, s, pb], end];
      } else {
        // Along the corridor that costs the least way up and down, counting how busy it already is.
        const cost = (c) => Math.abs(c.y - ay) + Math.abs(c.y - by) + 24 * Object.keys(load[c.y] || {}).length;
        const corridor = corridors.reduce((best, c) => (cost(c) < cost(best) ? c : best));
        (load[corridor.y] = load[corridor.y] || {})[edge.to] = true;
        const sc = slot(`corridor:${corridor.y}`, `in:${edge.to}:${sb}`, b.column * 1e4 + b.y, 7, corridor.spread);
        const [s1, s2] = [outOf(ga), into(gb)];
        points = [start, [gutterX(ga), ay, s1, pa], [gutterX(ga), corridor.y, s1, sc], [gutterX(gb), corridor.y, s2, sc], [gutterX(gb), by, s2, pb], end];
      }
      plans.push({ edge, points, arrives: `${edge.to}:${sb}`, leaves: `${edge.from}:${sa}` });
    }
    // How many arrows share each point of arrival and of departure.
    const shared = {};
    for (const plan of plans) {
      if (!plan.arrives) continue;
      shared[`in:${plan.arrives}`] = (shared[`in:${plan.arrives}`] || 0) + 1;
      shared[`out:${plan.leaves}`] = (shared[`out:${plan.leaves}`] || 0) + 1;
    }

    for (const group of Object.values(slots)) {
      group.items.sort((p, q) => (p.order < q.order ? -1 : p.order > q.order ? 1 : 0));
      const n = group.items.length;
      const step = n > 1 ? Math.min(group.step, (2 * group.spread) / (n - 1)) : 0;
      group.items.forEach((s, i) => (s.off = (i - (n - 1) / 2) * step + group.shift));
    }
    return plans.map(({ edge, points, arrives, leaves }) => {
      // The end at which the arrow runs alone, if any: "to", "from", or "both" for a straight one.
      const alone = !arrives ? 'both' : shared[`in:${arrives}`] === 1 ? 'to' : shared[`out:${leaves}`] === 1 ? 'from' : '';
      const resolved = points.map(([x, y, sx, sy]) => [x + (sx ? sx.off : 0), y + (sy ? sy.off : 0)]);
      // Drop points that repeat or lie on a straight run.
      const path = [];
      for (const p of resolved) {
        const [q, r] = [path[path.length - 1], path[path.length - 2]];
        if (q && Math.abs(q[0] - p[0]) < 0.5 && Math.abs(q[1] - p[1]) < 0.5) continue;
        if (q && r && ((Math.abs(r[0] - q[0]) < 0.5 && Math.abs(q[0] - p[0]) < 0.5) || (Math.abs(r[1] - q[1]) < 0.5 && Math.abs(q[1] - p[1]) < 0.5))) path.pop();
        path.push(p);
      }
      return { edge, path, alone };
    });
  }

  function roundedPath(points, radius) {
    let d = `M${points[0][0]},${points[0][1]}`;
    for (let i = 1; i < points.length - 1; i += 1) {
      const [p0, p1, p2] = [points[i - 1], points[i], points[i + 1]];
      const d1 = Math.hypot(p1[0] - p0[0], p1[1] - p0[1]);
      const d2 = Math.hypot(p2[0] - p1[0], p2[1] - p1[1]);
      const r = Math.min(radius, d1 / 2, d2 / 2);
      if (r < 0.5) {
        d += `L${p1[0]},${p1[1]}`;
        continue;
      }
      const start = [p1[0] - ((p1[0] - p0[0]) / d1) * r, p1[1] - ((p1[1] - p0[1]) / d1) * r];
      const end = [p1[0] + ((p2[0] - p1[0]) / d2) * r, p1[1] + ((p2[1] - p1[1]) / d2) * r];
      d += `L${start[0]},${start[1]}Q${p1[0]},${p1[1]} ${end[0]},${end[1]}`;
    }
    const last = points[points.length - 1];
    return `${d}L${last[0]},${last[1]}`;
  }

  // Where an arrow's verb goes. Arrows merge into trunks, so a label is only clear on the stretch next to an
  // end where the arrow runs alone. It is put as close to that end as there is room; without room, nowhere.
  function labelNear(path, end, text, taken) {
    const [w, h] = [text.length * 5.8 + 10, 13];
    const points = end === 'to' ? [...path].reverse() : path;
    let total = 0;
    for (let i = 0; i < points.length - 1; i += 1) total += Math.hypot(points[i + 1][0] - points[i][0], points[i + 1][1] - points[i][1]);
    const at = (distance) => {
      let left = distance;
      for (let i = 0; i < points.length - 1; i += 1) {
        const [p, q] = [points[i], points[i + 1]];
        const length = Math.hypot(q[0] - p[0], q[1] - p[1]);
        if (left <= length || i === points.length - 2) {
          const t = length ? clamp(left / length, 0, 1) : 0;
          return [p[0] + (q[0] - p[0]) * t, p[1] + (q[1] - p[1]) * t];
        }
        left -= length;
      }
      return points[0];
    };
    // The width is an estimate on the generous side, so a little overlap is none.
    const free = (box) => !taken.some((o) => box.l + 4 < o.r && box.r - 4 > o.l && box.t < o.b && box.b > o.t);
    const from = end === 'both' ? total / 2 : 14;
    for (let distance = from; distance <= Math.min(total - 8, from + 150); distance += 5) {
      const [x, y] = at(distance);
      const box = { x, y, l: x - w / 2, r: x + w / 2, t: y - h / 2, b: y + h / 2 };
      if (!free(box)) continue;
      taken.push(box);
      return box;
    }
    return null;
  }

  // ---------------------------------------------------------------- lens items
  // The rail lists the bundle-level things of the active lens; each one knows which resources it touches.
  const BLOCKS = ['bundle', 'include', 'variables', 'artifacts', 'presets', 'run_as', 'permissions', 'sync', 'workspace'];
  const size = (value) => (Array.isArray(value) ? value.length : value && typeof value === 'object' ? Object.keys(value).length : 0);

  function lensItems() {
    if (state.lens === 'structure') {
      return BLOCKS.filter((id) => size(CFG[id]) > 0).map((id) => ({
        id,
        label: id,
        count: ['include', 'variables', 'artifacts', 'permissions'].includes(id) ? size(CFG[id]) : undefined,
        goLens: id === 'variables' ? 'variables' : undefined,
        touches: {},
      }));
    }
    if (state.lens === 'variables') {
      return variables.map((v) => {
        const touches = {};
        for (const [id, touch] of Object.entries(varTouches(v.name))) touches[id] = touch.label + (touch.more ? ` +${touch.more}` : '');
        return { id: v.name, label: v.name, value: show(varValue(v)), touches };
      });
    }
    const groups = { create: {}, update: {}, recreate: {}, skip: {} };
    for (const [id, plan] of Object.entries(plans)) (groups[plan.action] || groups.skip)[id] = plan.action === 'skip' ? 'unchanged' : ACTIONS[plan.action].label;
    const items = ['create', 'update', 'recreate']
      .filter((action) => Object.keys(groups[action]).length)
      .map((action) => ({ id: action, label: `${Object.keys(groups[action]).length} to ${action}`, cls: action, touches: groups[action] }));
    if (planDeletes.length) items.push({ id: 'delete', label: `${planDeletes.length} to delete`, cls: 'delete', touches: {} });
    items.push({ id: 'skip', label: `${Object.keys(groups.skip).length} unchanged`, cls: 'none', touches: groups.skip });
    return items;
  }

  // ---------------------------------------------------------------- toolbar and overlays
  function renderToolbar() {
    const bundle = CFG.bundle || {};
    const host = ((CFG.workspace || {}).host || '').replace(/^https?:\/\//, '');
    const buttons = LENSES.map(([id, label]) => {
      const off = id === 'changes' && !PLAN;
      const title = off ? ' title="Planned changes are part of the page that &quot;bundle plan --output html&quot; prints"' : '';
      return `<button type="button" data-lens="${id}" class="${id === state.lens ? 'on' : ''}" aria-pressed="${id === state.lens}"${off ? ' disabled' : ''}${title}>${label}</button>`;
    }).join('');
    $('#toolbar').innerHTML = `
      <span class="name">${esc(bundle.name || 'bundle')}</span>
      <span class="meta">
        ${bundle.target ? `<span>target</span><span class="tag">${esc(bundle.target)}</span>` : ''}
        ${bundle.mode ? `<span>${esc(bundle.mode)} mode</span>` : ''}
        ${host ? `<span>·</span><span>${esc(host)}</span>` : ''}
      </span>
      <span class="grow"></span>
      <span class="tg"><span class="tl">Lens</span><span class="seg" role="group">${buttons}</span></span>
      <label class="search"><input id="q" placeholder="Find a resource" value="${esc(state.query)}" aria-label="Find a resource"></label>`;
    document.title = `${bundle.name || 'Bundle'}${bundle.target ? ` (${bundle.target})` : ''} · bundle canvas`;
  }

  function renderHud() {
    $('#zoomctl').innerHTML = `
      <button type="button" data-zoom="out" aria-label="Zoom out">−</button>
      <span id="zoomlabel"></span>
      <button type="button" data-zoom="in" aria-label="Zoom in">+</button>
      <button type="button" data-zoom="fit" class="wide" aria-label="Fit to screen">Fit</button>`;
    const line = (dash) =>
      `<svg width="34" height="9" aria-hidden="true"><path d="M1,4.5H28" fill="none" stroke="#93a1ae" stroke-width="1.4" ${dash ? `stroke-dasharray="${dash}" stroke-linecap="round"` : ''}/><path d="M26,1.5 33,4.5 26,7.5Z" fill="#93a1ae"/></svg>`;
    $('#legend').innerHTML = `<div class="row">${line()}uses, through a <span class="mono">\${resources…}</span> reference</div>
      <div class="row"><svg width="34" height="12" aria-hidden="true"><path d="M6,0V7H30" fill="none" stroke="#b4c0cb" stroke-width="1.2"/></svg>is in (catalog ▸ schema ▸ object)</div>
      <div class="row">${line('1 4')}is in, across lanes</div>
      <div class="row">Hover or select a resource to read all of its arrows.</div>`;
    applyView();
  }

  // ---------------------------------------------------------------- world
  function badgeHTML(node) {
    if (state.lens === 'changes') {
      const plan = plans[node.id];
      if (!plan || plan.action === 'skip') return '';
      const action = ACTIONS[plan.action];
      return `<span class="badge b-${plan.action}">${action.label}</span>`;
    }
    if (state.lens === 'variables') {
      const count = Object.keys(node.vars).length;
      return count ? `<span class="badge b-var">${count} variable${count === 1 ? '' : 's'}</span>` : '';
    }
    return '';
  }

  function nodeHTML(node) {
    const r = L.rects[node.id];
    const unchanged = PLAN && plans[node.id].action === 'skip';
    const style = `left:${r.x}px;top:${r.y}px;width:${r.w}px;height:${r.h}px;--silo:${LANES[node.lane].color}`;
    return `<div class="node ${unchanged ? 'unchanged' : ''}" data-res="${esc(node.id)}" role="button" tabindex="0" aria-label="${esc(node.kind.label)} ${esc(node.key)}" title="${esc(node.path)}" style="${style}">
      <div class="tt"><div class="t1">${esc(node.key)}</div><div class="t2">${esc(subtitle(node))}</div></div>${badgeHTML(node)}</div>`;
  }

  function railHTML() {
    const lead = { structure: `databricks.yml`, variables: 'Variables', changes: `Plan · ${esc((CFG.bundle || {}).target || '')}` }[state.lens];
    const pills = lensItems()
      .map((item) => {
        const value = item.value !== undefined ? `<span class="v">${esc(item.value)}</span>` : '';
        const count = item.count !== undefined ? `<span class="n">${item.count}</span>` : '';
        return `<div class="pill ${item.cls || ''}" data-item="${esc(item.id)}" role="button" tabindex="0">${esc(item.label)}${value}${count}</div>`;
      })
      .join('');
    return `<div class="rail" id="rail" style="left:${MARGIN - LANE.pad}px;bottom:${L.h - TOP + 12}px;max-width:${Math.max(L.w - 2 * (MARGIN - LANE.pad), 420)}px">${lead ? `<span class="rl">${lead}</span>` : ''}${pills}</div>`;
  }

  function buildWorld() {
    const world = $('#world');
    if (!nodes.length) {
      world.innerHTML = '';
      if (!$('.empty')) $('#canvas').insertAdjacentHTML('beforeend', '<div class="empty">This bundle defines no resources for this target.</div>');
      return;
    }
    L = L || layout();
    world.style.width = `${L.w}px`;
    world.style.height = `${L.h}px`;
    world.className = `world ${state.lens}`;
    let html = L.lanes
      .map((lane) => {
        const kind = LANES[lane.id];
        return `<div class="lane" data-lane="${lane.id}" style="left:${lane.x}px;top:${lane.y}px;width:${lane.w}px;height:${lane.h}px;--silo:${kind.color}"><div class="lh"><i></i><b>${kind.label}</b><span>${kind.sub}</span></div></div>`;
      })
      .join('');
    html += `<svg id="edges" width="${L.w}" height="${L.h}"></svg>`;
    html += nodes.map(nodeHTML).join('');
    world.innerHTML = html + railHTML();
    drawEdges();
    L.railOver = Math.max(0, $('#rail').offsetHeight - 34);
    applyFocus();
  }

  function drawEdges() {
    const drawn = edges.filter((edge) => !edge.nested);
    const marker = (id, color) =>
      `<marker id="${id}" viewBox="0 0 8 8" refX="7.2" refY="4" markerWidth="8" markerHeight="8" markerUnits="userSpaceOnUse" orient="auto"><path d="M0.6,0.9 7.4,4 0.6,7.1Z" fill="${color}"/></marker>`;
    let paths = '';
    let labels = '';
    const taken = nodeBoxes();
    L.paths = {};
    for (const { edge, path, alone } of routeEdges(drawn)) {
      L.paths[edge.id] = path;
      paths += `<path class="edge ${edge.verb === 'in' ? 'contain' : ''}" data-edge="${esc(edge.id)}" d="${roundedPath(path, 7)}"/>`;
      // Without a focus, a verb is shown where it cannot be mistaken for another arrow's.
      const at = alone ? labelNear(path, alone, edge.verb, taken) : null;
      if (at) labels += `<text class="elabel" x="${at.x}" y="${at.y}">${esc(edge.verb)}</text>`;
    }
    const guides = L.guides.map((d) => `<path class="guide" d="${d}"/>`).join('');
    $('#edges').innerHTML = `<defs>${marker('arrow', '#93a1ae')}${marker('arrow-on', ACCENT)}</defs>${guides}<g id="conns"></g>${paths}<g id="labels">${labels}</g><g id="focuslabels"></g>`;
  }
  const nodeBoxes = () => Object.values(L.rects).map((r) => ({ l: r.x, r: r.x + r.w, t: r.y, b: r.y + r.h }));

  // The verbs of the arrows of the focused resource, each next to the resource at the other end.
  function drawFocusLabels(id) {
    const group = $('#focuslabels');
    if (!group) return;
    let html = '';
    if (id) {
      const taken = nodeBoxes();
      for (const edge of edges) {
        const path = L.paths[edge.id];
        if (!path || (edge.from !== id && edge.to !== id)) continue;
        const end = path.length === 2 ? 'both' : edge.from === id ? 'to' : 'from';
        const at = labelNear(path, end, edge.verb, taken);
        if (at) html += `<text class="elabel on" x="${at.x}" y="${at.y}">${esc(edge.verb)}</text>`;
      }
    }
    group.innerHTML = html;
  }

  // Dashed lines from the active rail pill to every resource it touches.
  function drawConnectors(itemId, on) {
    const group = $('#conns');
    if (!group) return;
    const pill = itemId ? $$('.pill').find((el) => el.dataset.item === itemId) : null;
    if (!pill || !on) {
      group.innerHTML = '';
      return;
    }
    const rail = $('#rail');
    const px = rail.offsetLeft + pill.offsetLeft + pill.offsetWidth / 2;
    const py = rail.offsetTop + pill.offsetTop + pill.offsetHeight;
    let html = '';
    for (const id of on) {
      const r = L.rects[id];
      if (!r) continue;
      const nx = r.x + r.w / 2;
      const reach = clamp((r.y - py) * 0.5, 16, 140);
      html += `<path class="conn" d="M${px},${py}C${px},${py + reach} ${nx},${r.y - reach} ${nx},${r.y}"/>`;
    }
    group.innerHTML = html;
  }

  // ---------------------------------------------------------------- focus (hover, selection, search)
  const matches = (node, query) => [node.key, displayName(node), node.kind.label, node.type].some((text) => text.toLowerCase().includes(query));

  function applyFocus() {
    const world = $('#world');
    if (!L) return;
    const focus = state.hover || state.sel;
    const query = state.query.trim().toLowerCase();
    let on = null;
    let traces = {};
    let itemId = null;
    const edgesOn = new Set();
    if (focus && focus.kind === 'res' && byId[focus.id]) {
      on = new Set([focus.id]);
      for (const edge of edges) {
        if (edge.from !== focus.id && edge.to !== focus.id) continue;
        on.add(edge.from);
        on.add(edge.to);
        edgesOn.add(edge.id);
      }
    } else if (focus && (focus.kind === 'item' || focus.kind === 'var')) {
      const item = lensItems().find((candidate) => candidate.id === focus.id);
      if (item) {
        itemId = item.id;
        if (Object.keys(item.touches).length) {
          on = new Set(Object.keys(item.touches));
          traces = item.touches;
        }
      }
    } else if (query) {
      on = new Set(nodes.filter((node) => matches(node, query)).map((node) => node.id));
    }
    world.classList.toggle('focus', Boolean(on));
    for (const el of $$('.node', world)) {
      const id = el.dataset.res;
      el.classList.toggle('on', Boolean(on) && on.has(id));
      el.classList.toggle('sel', Boolean(state.sel) && state.sel.kind === 'res' && state.sel.id === id);
      let tag = $(':scope > .trace', el);
      if (traces[id] && state.lens === 'variables') {
        if (!tag) {
          tag = document.createElement('div');
          tag.className = 'trace';
          el.appendChild(tag);
        }
        tag.textContent = traces[id];
      } else if (tag) {
        tag.remove();
      }
    }
    for (const el of $$('.edge', world)) el.classList.toggle('on', edgesOn.has(el.dataset.edge));
    drawFocusLabels(edgesOn.size ? focus.id : null);
    for (const el of $$('.pill', world)) el.classList.toggle('on', el.dataset.item === itemId);
    drawConnectors(state.lens === 'variables' ? itemId : null, on);
  }

  // ---------------------------------------------------------------- inspector
  const chip = (id) => {
    const node = byId[id];
    return `<span class="chip" data-res="${esc(id)}" role="button" tabindex="0" style="--silo:${LANES[node.lane].color}" title="${esc(node.path)}"><i></i><span>${esc(node.key)}</span></span>`;
  };
  const varChip = (name) =>
    `<span class="tok" data-var="${esc(name)}" role="button" tabindex="0" title="\${var.${esc(name)}}">${esc(name)}</span>`;

  // An expression such as "${var.catalog}.${resources.schemas.sales.name}", with what it refers to made clickable.
  const template = (text) =>
    esc(text).replace(/\$\{([^}]+)\}/g, (whole, ref) => {
      const parts = ref.split('.');
      if ((parts[0] === 'var' || parts[0] === 'variables') && varByName[parts[1]]) return varChip(parts[1]);
      if (parts[0] === 'resources' && byId[`${parts[1]}.${parts[2]}`]) return `${chip(`${parts[1]}.${parts[2]}`)}<span class="muted">.${esc(parts.slice(3).join('.'))}</span>`;
      return `<span class="tok sys">${whole}</span>`;
    });

  const section = (heading, body, aside = '') => `<div class="sec"><h3>${heading}${aside ? `<em>${aside}</em>` : ''}</h3>${body}</div>`;
  const header = (heading, path, color) =>
    `<div class="ih" style="--silo:${color || '#7a8794'}"><div><h2>${heading}</h2><div class="path">${path}</div></div><button class="x" type="button" data-close aria-label="Close">×</button></div>`;
  const statusBadge = (action) => {
    if (action === 'skip') return `<span class="st" style="color:var(--text-2);border-color:var(--border)">No changes</span>`;
    const tone = action === 'create' ? 'good' : action === 'update' ? 'warn' : 'crit';
    return `<span class="st" style="color:var(--${tone});background:var(--${tone}-bg);border-color:var(--${tone}-line)">${ACTIONS[action].text}</span>`;
  };
  const short = (value, max = 160) => {
    const text = show(value);
    return text.length > max ? `${text.slice(0, max)}…` : text;
  };
  const locList = (path) =>
    definedAt(path)
      .map((loc) => `<div><span class="mono">${esc(loc)}</span></div>`)
      .join('');
  // A value in a change, with the empty string shown as such instead of as nothing.
  const planned = (value) => (value === '' ? '""' : short(value, 80));
  const changeHTML = (change) =>
    `<div class="change"><b>${esc(change.field)}</b>: ${change.old === undefined ? '' : `${esc(planned(change.old))} → `}${change.new === undefined ? '<span class="muted">(removed)</span>' : esc(planned(change.new))}</div>`;

  // The configuration of a resource as a tree: one row per value, nested values folded.
  function treeHTML(value, path, depth) {
    const keys = Array.isArray(value) ? value.map((_, i) => i) : Object.keys(value);
    let html = '';
    for (const key of keys) {
      const child = value[key];
      const at = join(path, key);
      const label = typeof key === 'number' ? itemName(child) || `[${key}]` : key;
      if (child !== null && typeof child === 'object') {
        if (!size(child)) continue;
        const scalars = Array.isArray(child) && child.every((item) => item === null || typeof item !== 'object');
        if (scalars && JSON.stringify(child).length < 60 && !child.some((_, i) => EXPR[join(at, i)])) {
          html += rowHTML(label, child.join(', '), at);
          continue;
        }
        const loc = definedAt(at)[0];
        html += `<details><summary>${esc(label)}<em>${size(child)} ${Array.isArray(child) ? 'items' : 'fields'}${EXPR[at] ? ` · ${esc(EXPR[at])}` : ''}${loc ? ` · ${esc(loc)}` : ''}</em></summary><div class="kids">${treeHTML(child, at, depth + 1)}</div></details>`;
        continue;
      }
      html += rowHTML(label, child, at);
    }
    return html;
  }
  function rowHTML(label, value, at) {
    const text = show(value);
    const expr = EXPR[at] ? `<span class="expr">${template(EXPR[at])}</span>` : '';
    return `<div class="row"><span class="k">${esc(label)}</span><span class="v" title="${esc(text.length > 160 ? text.slice(0, 2000) : '')}">${esc(short(text))}</span>${expr}</div>`;
  }

  const HIDDEN = ['id', 'url', 'modified_status'];

  function resourceInspector(node) {
    const v = node.value;
    let html = header(esc(displayName(node)), esc(node.path), LANES[node.lane].color);
    html += `<div class="itabs"><button type="button" data-tab="overview" class="${state.tab === 'overview' ? 'on' : ''}">Overview</button><button type="button" data-tab="json" class="${state.tab === 'json' ? 'on' : ''}">JSON</button></div>`;
    if (state.tab === 'json') {
      return `${html}<pre class="json">${esc(JSON.stringify(v, null, 2))}</pre><div class="sec"><p class="muted">The configuration as resolved for this target.</p></div>`;
    }

    const text = v.description || v.comment;
    if (typeof text === 'string' && text) html += `<div class="sec"><p>${esc(text)}</p></div>`;

    const facts = [`<dt>Type</dt><dd>${esc(node.kind.label)}</dd>`];
    if (v.id) facts.push(`<dt>ID</dt><dd class="mono">${esc(v.id)}</dd>`);
    if (v.modified_status) facts.push(`<dt>Status</dt><dd>${esc(v.modified_status)}</dd>`);
    let open = '';
    if (typeof v.url === 'string' && /^https?:\/\//.test(v.url)) {
      open = `<div class="actions" style="margin-top:10px"><a class="btn small" href="${esc(v.url)}" target="_blank" rel="noopener">Open in workspace</a></div>`;
    }
    // Only the summary reads what is deployed; a plan does not say.
    html += section('Resource', `<dl class="kv">${facts.join('')}</dl>${open}`, v.id ? 'deployed' : PLAN ? '' : 'not deployed');

    if (PLAN) {
      const plan = plans[node.id];
      html += section(`On deploy to ${esc((CFG.bundle || {}).target || 'this target')}`, `${statusBadge(plan.action)}${plan.changes.map(changeHTML).join('')}`, plan.changes.length ? `${plan.changes.length} field${plan.changes.length === 1 ? '' : 's'}` : '');
    }

    if (Array.isArray(v.tasks) && v.tasks.length) {
      const tasks = v.tasks
        .map((task) => {
          const kind = Object.keys(task || {}).find((key) => key.endsWith('_task')) || '';
          return `<span class="task" title="${esc(kind.replace(/_/g, ' '))}">${esc(task.task_key || '')}</span>`;
        })
        .join('');
      html += section('Tasks', `<div class="mini">${tasks}</div>`, `${v.tasks.length}`);
    }

    const relation = (list, other) =>
      `<div class="rel">${list
        .map((edge) => `<div><span class="verb">${esc(edge.verb)}</span><span>${chip(edge[other])}</span>${edge.uses.map((use) => `<span class="field">${esc(use.field)}${use.expr ? ` = ${esc(use.expr)}` : ''}</span>`).join('')}</div>`)
        .join('')}</div>`;
    const uses = edges.filter((edge) => edge.from === node.id);
    const usedBy = edges.filter((edge) => edge.to === node.id);
    if (uses.length) html += section('Uses', relation(uses, 'to'), `${uses.length}`);
    if (usedBy.length) html += section('Used by', relation(usedBy, 'from'), `${usedBy.length}`);

    const names = Object.keys(node.vars);
    if (names.length) {
      html += section(
        'Variables',
        `<div class="list">${names.map((name) => `<div>${varChip(name)}<span class="muted mono">${esc(short(varValue(varByName[name]), 28))}</span><span class="r">${esc(node.vars[name].map(lastField).join(', '))}</span></div>`).join('')}</div>`,
        `${names.length}`,
      );
    }

    const settings = Object.fromEntries(Object.entries(v).filter(([key]) => !HIDDEN.includes(key)));
    html += section('Settings', `<div class="tree">${treeHTML(settings, node.path, 0)}</div>`, 'resolved for this target');

    const defined = locList(node.path);
    if (defined) html += section('Defined in', `<div class="list">${defined}</div>`);
    return html;
  }

  function variableInspector(v) {
    const value = varValue(v);
    const kind = v.def.lookup ? 'lookup' : v.def.type || (value !== null && typeof value === 'object' ? 'complex' : 'string');
    const fields = v.uses.map((use) => `<div>${chip(use.id)}<span class="r">${esc(use.field)}</span></div>`).join('');
    const touched = new Set(v.uses.map((use) => use.id));
    let html = header(esc(v.name), `variables.${esc(v.name)} · ${esc(kind)}`, ACCENT);
    if (v.def.description) html += `<div class="sec"><p>${esc(v.def.description)}</p></div>`;
    html += section(`Value in ${esc((CFG.bundle || {}).target || 'this target')}`, `<div class="big">${esc(typeof value === 'string' ? value : JSON.stringify(value, null, 2) || '')}</div>`);
    const facts = [];
    if (v.def.lookup) facts.push(`<dt>Lookup</dt><dd class="mono">${esc(Object.entries(v.def.lookup).map(([key, name]) => `${key}: ${name}`).join(', '))}</dd>`);
    if (v.def.default !== undefined && show(v.def.default) !== show(value)) facts.push(`<dt>Default</dt><dd class="mono">${esc(short(v.def.default))}</dd>`);
    for (const key of ['default', 'value']) {
      const expr = EXPR[`variables.${v.name}.${key}`];
      if (expr) facts.push(`<dt>Written as</dt><dd>${template(expr)}</dd>`);
      if (expr) break;
    }
    if (facts.length) html += section('Definition', `<dl class="kv">${facts.join('')}</dl>`);
    html += section('Used in', fields ? `<div class="list">${fields}</div>` : '<p class="muted">No resource uses this variable directly.</p>', `${v.uses.length} field${v.uses.length === 1 ? '' : 's'} · ${touched.size} resource${touched.size === 1 ? '' : 's'}`);
    if (v.feeds.length) html += section('Part of', `<div class="list">${v.feeds.map((name) => `<div>${varChip(name)}</div>`).join('')}</div>`, 'other variables');
    const defined = locList(`variables.${v.name}`);
    if (defined) html += section('Defined in', `<div class="list">${defined}</div>`);
    return html;
  }

  const touchList = (touches) =>
    `<div class="list">${Object.entries(touches)
      .map(([id, label]) => `<div>${chip(id)}<span class="r">${esc(label)}</span></div>`)
      .join('')}</div>`;

  function itemInspector(item) {
    const target = (CFG.bundle || {}).target || '';
    if (state.lens === 'variables') return variableInspector(varByName[item.id]);
    if (state.lens === 'changes') {
      if (item.id === 'delete') {
        const rows = planDeletes.map((id) => `<div><span class="mono">${esc(id)}</span></div>`).join('');
        return (
          header(esc(item.label), `bundle plan · ${esc(target)}`, '#c5283f') +
          section('Removed from the configuration', `<div class="list">${rows}</div><p class="muted" style="margin-top:8px">Still deployed, but no longer configured, so it is not on the canvas. Deploying deletes it.</p>`)
        );
      }
      const body = Object.keys(item.touches)
        .map((id) => `<div style="margin-bottom:10px">${chip(id)}${plans[id].changes.map(changeHTML).join('')}</div>`)
        .join('');
      return header(esc(item.label), `bundle plan · ${esc(target)}`, '#7a8794') + section('Resources', body || '<p class="muted">None.</p>', `${Object.keys(item.touches).length}`);
    }
    const defined = locList(item.id);
    return (
      header(esc(item.id), 'databricks.yml', '#7a8794') +
      `<pre class="json">${esc(JSON.stringify(CFG[item.id], null, 2))}</pre>` +
      (defined ? section('Defined in', `<div class="list">${defined}</div>`) : '')
    );
  }

  function bundleInspector() {
    const bundle = CFG.bundle || {};
    const workspace = CFG.workspace || {};
    const perLane = {};
    for (const node of nodes) perLane[node.lane] = (perLane[node.lane] || 0) + 1;
    const counts = Object.entries(LANES)
      .filter(([id]) => perLane[id])
      .map(([id, lane]) => `<span style="--silo:${lane.color}"><i></i>${lane.label} ${perLane[id]}</span>`)
      .join('');
    const facts = [];
    const fact = (label, value, mono) => value && facts.push(`<dt>${label}</dt><dd${mono ? ' class="mono"' : ''}>${esc(value)}</dd>`);
    fact('Target', bundle.target);
    fact('Mode', bundle.mode);
    fact('Workspace', workspace.host, true);
    fact('User', (workspace.current_user || {}).userName);
    fact('Root path', workspace.root_path, true);
    fact('Git', bundle.git && bundle.git.branch ? `${bundle.git.branch}${bundle.git.commit ? ` @ ${String(bundle.git.commit).slice(0, 8)}` : ''}` : '', true);
    const types = new Set(nodes.map((node) => node.type)).size;
    const checks = [
      `<div class="check"><span>${edges.length} reference${edges.length === 1 ? '' : 's'} between resources.</span></div>`,
      `<div class="check"><span>${variables.length} variable${variables.length === 1 ? '' : 's'}. <a class="link" data-lens="variables">Show on canvas</a></span></div>`,
    ];
    if (PLAN) {
      const changing = Object.values(plans).filter((plan) => plan.action !== 'skip').length + planDeletes.length;
      checks.push(`<div class="check"><span>${changing} pending change${changing === 1 ? '' : 's'} on the next deploy. <a class="link" data-lens="changes">Show on canvas</a></span></div>`);
    }
    return (
      header(esc(bundle.name || 'bundle'), 'bundle', '#7a8794') +
      section('Target', `<dl class="kv">${facts.join('')}</dl>`) +
      section('Resources', `<div class="counts">${counts}</div>`, `${nodes.length} resource${nodes.length === 1 ? '' : 's'} · ${types} type${types === 1 ? '' : 's'}`) +
      section('On the canvas', checks.join('')) +
      `<div class="sec"><p class="muted">Select a resource to see its settings and what it uses. Pick a lens to trace variables${PLAN ? ' or planned changes' : ''} onto the canvas.</p></div>` +
      `<div class="sec"><p class="muted">Printed by <span class="mono">databricks ${esc(DATA.command || 'bundle summary')} --output html</span>, Databricks CLI v${esc(DATA.cli_version || '')}. Nothing on this page is loaded from the network.</p></div>`
    );
  }

  function renderInspector() {
    const panel = $('#inspector');
    const sel = state.sel;
    let html;
    if (sel && sel.kind === 'res' && byId[sel.id]) html = resourceInspector(byId[sel.id]);
    else {
      const item = sel && (sel.kind === 'item' || sel.kind === 'var') ? lensItems().find((candidate) => candidate.id === sel.id) : null;
      html = item ? itemInspector(item) : bundleInspector();
    }
    panel.innerHTML = html;
    panel.scrollTop = 0;
  }

  // ---------------------------------------------------------------- view (zoom / pan)
  function applyView() {
    $('#world').style.transform = `translate(${state.pan.x}px, ${state.pan.y}px) scale(${state.zoom})`;
    const label = $('#zoomlabel');
    if (label) label.textContent = `${Math.round(state.zoom * 100)}%`;
  }
  function fit() {
    if (!L) return;
    const canvas = $('#canvas');
    const pad = 14;
    const hud = 50;
    const height = L.h + L.railOver;
    const freeHeight = canvas.clientHeight - pad - hud;
    state.zoom = clamp(Math.min((canvas.clientWidth - pad * 2) / L.w, freeHeight / height), 0.3, 1.1);
    state.pan = {
      x: Math.round((canvas.clientWidth - L.w * state.zoom) / 2),
      y: pad + Math.round(Math.max(0, freeHeight - height * state.zoom) / 2 + L.railOver * state.zoom),
    };
    state.userView = false;
    applyView();
  }
  function zoomAt(factor, cx, cy) {
    const zoom = clamp(state.zoom * factor, 0.3, 2.5);
    state.pan = { x: cx - (cx - state.pan.x) * (zoom / state.zoom), y: cy - (cy - state.pan.y) * (zoom / state.zoom) };
    state.zoom = zoom;
    state.userView = true;
    applyView();
  }

  // ---------------------------------------------------------------- updates
  function refresh({ world = false, refit = false } = {}) {
    if (world) {
      renderToolbar();
      buildWorld();
      renderHud();
    } else {
      applyFocus();
    }
    renderInspector();
    if (refit) fit();
  }
  const select = (sel) => {
    state.sel = sel;
    state.hover = null;
    if (!sel || sel.kind !== 'res') state.tab = 'overview';
    refresh();
  };
  const setLens = (lens, sel) => {
    if (lens === 'changes' && !PLAN) return;
    state.lens = lens;
    state.hover = null;
    state.sel = sel !== undefined ? sel : state.sel && state.sel.kind === 'res' ? state.sel : null;
    refresh({ world: true, refit: !state.userView });
  };

  let panned = false;
  document.addEventListener('click', (event) => {
    const hit = (selector) => event.target.closest(selector);
    let el;
    if ((el = hit('[data-lens]'))) return setLens(el.dataset.lens);
    if ((el = hit('[data-tab]'))) {
      state.tab = el.dataset.tab;
      return renderInspector();
    }
    if (hit('[data-close]')) return select(null);
    if ((el = hit('[data-zoom]'))) {
      const canvas = $('#canvas');
      if (el.dataset.zoom === 'fit') return fit();
      return zoomAt(el.dataset.zoom === 'in' ? 1.2 : 1 / 1.2, canvas.clientWidth / 2, canvas.clientHeight / 2);
    }
    if ((el = hit('[data-var]'))) return setLens('variables', { kind: 'item', id: el.dataset.var });
    if ((el = hit('[data-item]'))) {
      const item = lensItems().find((candidate) => candidate.id === el.dataset.item);
      if (item && item.goLens) return setLens(item.goLens, null);
      const same = state.sel && state.sel.kind !== 'res' && state.sel.id === el.dataset.item;
      return select(same ? null : { kind: 'item', id: el.dataset.item });
    }
    if ((el = hit('[data-res]'))) return select({ kind: 'res', id: el.dataset.res });
    if (hit('#canvas') && !hit('.hud') && !panned) return select(null);
    return undefined;
  });

  document.addEventListener('keydown', (event) => {
    if (event.key === 'Escape') return select(null);
    if ((event.key === 'Enter' || event.key === ' ') && event.target.matches('[role="button"]')) {
      event.preventDefault();
      event.target.click();
    }
    return undefined;
  });

  document.addEventListener('input', (event) => {
    if (event.target.id !== 'q') return;
    state.query = event.target.value;
    applyFocus();
  });

  const hoverFrom = (event) => {
    const node = event.target.closest('.node[data-res]');
    if (node) return { kind: 'res', id: node.dataset.res };
    const pill = event.target.closest('.pill[data-item]');
    if (pill) return { kind: 'item', id: pill.dataset.item };
    return null;
  };
  document.addEventListener('mouseover', (event) => {
    const next = hoverFrom(event);
    const current = state.hover;
    if ((next && current && next.kind === current.kind && next.id === current.id) || (!next && !current)) return;
    state.hover = next;
    applyFocus();
  });

  const canvas = $('#canvas');
  let drag = null;
  canvas.addEventListener('pointerdown', (event) => {
    panned = false;
    if (event.target.closest('.node, .pill, .hud')) return;
    drag = { x: event.clientX, y: event.clientY, px: state.pan.x, py: state.pan.y };
    canvas.setPointerCapture(event.pointerId);
  });
  canvas.addEventListener('pointermove', (event) => {
    if (!drag) return;
    const dx = event.clientX - drag.x;
    const dy = event.clientY - drag.y;
    if (!panned && Math.abs(dx) + Math.abs(dy) < 4) return;
    panned = true;
    canvas.classList.add('panning');
    state.pan = { x: drag.px + dx, y: drag.py + dy };
    state.userView = true;
    applyView();
  });
  const endDrag = () => {
    drag = null;
    canvas.classList.remove('panning');
  };
  canvas.addEventListener('pointerup', endDrag);
  canvas.addEventListener('pointercancel', endDrag);
  canvas.addEventListener(
    'wheel',
    (event) => {
      event.preventDefault();
      const box = canvas.getBoundingClientRect();
      zoomAt(Math.exp(-event.deltaY * 0.0015), event.clientX - box.left, event.clientY - box.top);
    },
    { passive: false },
  );
  window.addEventListener('resize', () => {
    if (!state.userView) fit();
  });

  // For checks from outside the page: what was drawn.
  window.BUNDLE_CANVAS = { nodes: nodes.length, edges: edges.length, drawnEdges: edges.filter((edge) => !edge.nested).length, variables: variables.length };

  refresh({ world: true, refit: true });
})();
