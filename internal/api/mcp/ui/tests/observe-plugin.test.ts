import assert from "node:assert/strict";
import { readdir, readFile, realpath } from "node:fs/promises";
import { join, relative } from "node:path";
import { fileURLToPath } from "node:url";
import test from "node:test";
import { runInNewContext } from "node:vm";

const root = new URL("../../../../../", import.meta.url);
const plugin = new URL("plugins/paprika-observe/", root);
const read = async (path: string) => JSON.parse(await readFile(new URL(path, plugin), "utf8"));
const endpoint = "https://paprika.benebsworth.com/observe/mcp";

test("observe is an optional separate package with consistent supported manifests", async () => {
  const [portable, codex, claude, mcp, compatibility] = await Promise.all([
    read("plugin.json"), read(".codex-plugin/plugin.json"), read(".claude-plugin/plugin.json"), read("mcp.json"), read(".mcp.json"),
  ]);
  assert.equal(portable.$schema, "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json");
  for (const manifest of [portable, codex, claude]) {
    assert.equal(manifest.name, "paprika-observe");
    assert.equal(manifest.version, "0.3.0");
    assert.equal(manifest.description, portable.description);
  }
  assert.deepEqual(codex.interface, portable.extensions["com.openai"].interface);
  assert.deepEqual(codex.interface.capabilities, ["Read", "Write"]);
  assert.ok(codex.interface.shortDescription.length <= 30, "plugin subtitle must fit the listing");
  const prompts = codex.interface.defaultPrompt;
  assert.ok(Array.isArray(prompts) && prompts.length >= 1 && prompts.length <= 3,
    "Codex discards the entire prompt list above three entries");
  for (const prompt of prompts) assert.ok(typeof prompt === "string" && prompt.trim());
  for (const manifest of [codex, claude]) {
    assert.equal(manifest.mcpServers, "./.mcp.json");
    assert.equal(manifest.skills, "./skills/");
  }
  assert.deepEqual(compatibility, { mcpServers: { paprika_observe: { type: "http", url: endpoint } } });
  assert.equal(mcp.$schema, "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json");
  assert.deepEqual(Object.keys(mcp.mcpServers), ["paprika_observe"]);
  assert.deepEqual(mcp.mcpServers.paprika_observe, {
    type: "streamable-http", url: endpoint,
    extensions: { "com.openai": { auth: { type: "oauth", client: { mode: "dcr" }, baseScopes: ["paprika:observe"], defaultScopes: ["paprika:observe"] } } },
  });
  const fleet = JSON.parse(await readFile(new URL("plugins/paprika/.mcp.json", root), "utf8"));
  assert.deepEqual(Object.keys(fleet.mcpServers), ["paprika_hosted"], "updating the fleet package must not attach a new connection");
  const icon = await realpath(new URL(codex.interface.logo, plugin));
  assert.ok(icon.startsWith(`${await realpath(plugin)}/assets/`));
});

test("marketplaces expose observe as an independent opt-in plugin", async () => {
  for (const path of [".agents/plugins/marketplace.json", ".claude-plugin/marketplace.json"]) {
    const marketplace = JSON.parse(await readFile(new URL(path, root), "utf8"));
    assert.equal(marketplace.plugins.filter((p: any) => p.name === "paprika-observe").length, 1);
    assert.equal(marketplace.plugins.filter((p: any) => p.name === "paprika").length, 1);
  }
});

test("only the canonical Observe package declares the paprika-observe and paprika-dashboards skill names", async () => {
  // Two same-named skills would both load on install. Walk the repository source tree,
  // skipping dependency, build and worktree directories, and collect every SKILL.md
  // whose frontmatter declares name: paprika-observe or name: paprika-dashboards.
  const skipped = new Set(["node_modules", "dist", "out", "coverage", "artifacts", ".git", ".worktrees", ".next"]);
  const declaringObserve: string[] = [];
  const declaringDashboards: string[] = [];
  const walk = async (directory: string): Promise<void> => {
    for (const entry of await readdir(directory, { withFileTypes: true })) {
      if (entry.isDirectory()) {
        // Dot directories such as .kimi-code are walked too; only VCS, worktree and build output is skipped.
        if (skipped.has(entry.name)) continue;
        await walk(join(directory, entry.name));
      } else if (entry.isFile() && entry.name === "SKILL.md") {
        const text = await readFile(join(directory, entry.name), "utf8");
        const rel = relative(fileURLToPath(root), join(directory, entry.name));
        // The name may be bare or quoted in the frontmatter.
        if (/^name:\s*["']?paprika-observe["']?\s*$/m.test(text)) declaringObserve.push(rel);
        if (/^name:\s*["']?paprika-dashboards["']?\s*$/m.test(text)) declaringDashboards.push(rel);
      }
    }
  };
  await walk(fileURLToPath(root));
  assert.deepEqual(declaringObserve.sort(), ["plugins/paprika-observe/skills/paprika-observe/SKILL.md"]);
  assert.deepEqual(declaringDashboards.sort(), ["plugins/paprika-observe/skills/paprika-dashboards/SKILL.md"]);
});

test("no shipped SKILL.md body contains a dollar sign followed by a digit or $ARGUMENTS", async () => {
  // Claude Code substitutes $ARGUMENTS, $ARGUMENTS[N] and the shorthand $0, $1, $2, ... with the
  // caller's arguments when a skill loads, so a literal PostgreSQL $1 in prose or examples is corrupted.
  const shipped: string[] = [];
  const walk = async (directory: string): Promise<void> => {
    for (const entry of await readdir(directory, { withFileTypes: true })) {
      const path = join(directory, entry.name);
      if (entry.isDirectory()) {
        if (entry.name !== "node_modules") await walk(path);
      } else if (entry.isFile() && entry.name === "SKILL.md") {
        shipped.push(path);
      }
    }
  };
  await walk(fileURLToPath(new URL("plugins/", root)));
  assert.ok(shipped.length >= 3, "the paprika, paprika-setup and paprika-observe skills must be found");
  for (const path of shipped) {
    const text = await readFile(path, "utf8");
    assert.doesNotMatch(
      text,
      /\$(?:\d|ARGUMENTS)/,
      `${relative(fileURLToPath(root), path)} contains a dollar sign followed by a digit or $ARGUMENTS. Claude Code substitutes these with the caller's arguments when the skill loads, corrupting the body. Describe positional parameters in words and move literal examples to a references/ file, which is read on demand and not substituted.`,
    );
  }
});

test("the merged records and SQL guidance stays in the canonical Observe skill", async () => {
  // Pins the typed-records and SQL binding text ported from the removed fleet copy.
  const skill = await readFile(new URL("skills/paprika-observe/SKILL.md", plugin), "utf8");
  assert.match(skill, /`query_records` returns bounded `columns` and `rows`/);
  assert.match(skill, /Records\s+never accept a metric projection/);
  assert.match(skill, /the SQL text stays fixed/);
  assert.match(skill, /unquoted\s+`\{\{service\}\}` placeholder/);
  assert.match(skill, /\{"range":"start"\}/);
  // The literal positional example lives in a reference file: read on demand, never substituted.
  assert.match(skill, /\[worked example\]\(references\/postgresql-bindings\.md\)/);
  const bindings = await readFile(new URL("skills/paprika-observe/references/postgresql-bindings.md", plugin), "utf8");
  assert.match(bindings, /WHERE service=\$1","parameters":\[\{\{service\}\}\]\}/);
  assert.match(skill, /verify-full TLS and an unprivileged\s+reader role/);
  assert.match(skill, /the Uptime connector rejects more than 100 rows/);
  assert.match(skill, /`Forbidden` means the backend refused the supplied credentials/);
});

test("observe skills teach declared variables with defaults and read the variable result fields", async () => {
  const skill = await readFile(new URL("skills/paprika-observe/SKILL.md", plugin), "utf8");
  assert.match(skill, /\*\*Variables\.\*\* Declare a shared filter as a dashboard variable with a `defaultValue` and static\s+`options`/);
  assert.match(skill, /Always ship a default: an unset variable fails\s+any query that uses it/);
  assert.match(skill, /`variableDefinitions` gives each variable's label, default and\s+options/);
  assert.match(skill, /named in\s+`warnings`/);
  const design = await readFile(new URL(".agents/skills/paprika-dashboard-design/SKILL.md", root), "utf8");
  assert.match(design, /^## Variables and filters$/m);
  assert.match(design, /Ship a default\. An unset variable is an error/);
  assert.match(design, /`warnings`/);
});

test("observe skill examples match real gateway schemas and preserve secure handoff boundaries", async () => {
  const [limitsSource, source, rangeSource, insightsSource, querySource, schemaSource, discoverySource, operationsSource, renderSource, validateSource, patchSource] = await Promise.all([
    readFile(new URL("internal/insights/checks.go", root), "utf8"),
    readFile(new URL("internal/observabilitygateway/tools.go", root), "utf8"),
    readFile(new URL("internal/observabilitygateway/tools_explore_range.go", root), "utf8"),
    readFile(new URL("internal/observabilitygateway/insights_tools.go", root), "utf8"),
    readFile(new URL("internal/observabilitygateway/insights_query.go", root), "utf8"),
    readFile(new URL("internal/observabilitygateway/insights_schema.go", root), "utf8"),
    readFile(new URL("internal/observabilitygateway/insights_discovery_tools.go", root), "utf8"),
    readFile(new URL("internal/observabilitygateway/insights_operations_tools.go", root), "utf8"),
    readFile(new URL("internal/observabilitygateway/insights_render.go", root), "utf8"),
    readFile(new URL("internal/observabilitygateway/insights_validate.go", root), "utf8"),
    readFile(new URL("internal/observabilitygateway/insights_patch_tools.go", root), "utf8"),
  ]);
  const schemas = new Map<string, any>();
  for (const match of (source + rangeSource).matchAll(/\bName:\s*"([^"]+)"(?:(?!\bName:\s*")[\s\S])*?\bInputSchema:\s*json\.RawMessage\(\s*`([^`]+)`\s*\)/g)) {
    schemas.set(match[1], JSON.parse(match[2]));
  }
  // query_metrics and query_logs are built by nativeQueryTool, whose tool name
  // is derived from the signal rather than a literal Name field.
  const nativeSource = source.slice(source.indexOf("func nativeQueryTool"), source.indexOf("func queryTracesTool"));
  const nativeSchema = nativeSource.match(/InputSchema:\s*json\.RawMessage\(fmt\.Sprintf\(\s*`([^`]+)`\s*,\s*metricFields\s*\)\)/);
  const metricFields = nativeSource.match(/metricFields\s*=\s*`([^`]+)`/);
  assert.ok(nativeSchema, "native query schema template must exist");
  assert.ok(metricFields, "metric-specific query options must exist");
  schemas.set("query_metrics", JSON.parse(nativeSchema[1].replace("%s", metricFields[1])));
  schemas.set("query_logs", JSON.parse(nativeSchema[1].replace("%s", "")));

  const idSchema = insightsSource.match(/const insightsIDSchema = `([^`]+)`/);
  const etagSchema = insightsSource.match(/const insightsETagSchema = `([^`]+)`/);
  const savedQuerySearchSchema = insightsSource.match(/const insightsSavedQuerySearchSchema = `([^`]+)`/);
  const dashDocSchema = insightsSource.match(/const dashboardDocumentSchema = (`[\s\S]+?`)\n/);
  const mergePatchSchema = patchSource.match(/const insightsMergePatchSchema = `([^`]+)`/);
  const widgetEditsSchema = patchSource.match(/const insightsWidgetEditsSchema = (`[\s\S]+?`)\n/);
  // The widget_ids bound is spliced in from the shared document limit, so the
  // declaration is a var and its literal comes from the Insights package.
  const dashboardSchema = querySource.match(/(?:const|var) dashboardQueryInputSchema = ([\s\S]+?)\n\n/);
  const widgetLimit = limitsSource.match(/const MaxDashboardWidgets = (\d+)/);
  const schemaInput = schemaSource.match(/const insightsSchemaInputSchema = `([^`]+)`/);
  const renderSchema = renderSource.match(/const dashboardRenderSchema = (`[\s\S]+?`)\n/);
  const chartRenderSchema = renderSource.match(/const chartRenderSchema = (`[\s\S]+?`)\n/);
  const validateSchema = validateSource.match(/const insightsValidateSchema = (`[\s\S]+?`)\n/);
  assert.ok(idSchema && etagSchema && savedQuerySearchSchema && dashDocSchema && mergePatchSchema && widgetEditsSchema && dashboardSchema && widgetLimit && schemaInput && renderSchema && chartRenderSchema && validateSchema, "insights tool schemas must exist");

  const expand = (expr: string) =>
    expr
      .replaceAll("` + dashboardDocumentSchema + `", dashDocSchema[1].replaceAll("` + insightsIDSchema + `", idSchema[1]).slice(1, -1))
      .replaceAll("` + insightsMergePatchSchema + `", mergePatchSchema[1])
      .replaceAll("` + insightsIDSchema + `", idSchema[1])
      .replaceAll("` + insightsETagSchema + `", etagSchema[1])
      .slice(1, -1);

  schemas.set("query_dashboard", JSON.parse(dashboardSchema[1]
    .replaceAll("` + strconv.Itoa(insightsDashboardWidgetLimit) + `", widgetLimit[1])
    .replaceAll("` + insightsIDSchema + `", idSchema[1]).slice(1, -1)));
  assert.equal(schemas.get("query_dashboard").properties.widget_ids.maxItems, Number(widgetLimit[1]));
  schemas.set("get_insights_schema", JSON.parse(schemaInput[1]));
  schemas.set("render_dashboard", JSON.parse(expand(renderSchema[1])));
  schemas.set("render_chart", JSON.parse(expand(chartRenderSchema[1])));
  schemas.set("validate_dashboard", JSON.parse(expand(validateSchema[1])));
  schemas.set("list_insights_providers", { type: "object", properties: {}, additionalProperties: false });
  schemas.set("list_dashboards", { type: "object", properties: {}, additionalProperties: false });
  schemas.set("list_saved_queries", JSON.parse(`{"type":"object","properties":{"provider_id":${idSchema[1]},"q":${savedQuerySearchSchema[1]}},"additionalProperties":false}`));
  schemas.set("get_dashboard", JSON.parse(`{"type":"object","properties":{"id":${idSchema[1]}},"required":["id"],"additionalProperties":false}`));
  schemas.set("get_saved_query", JSON.parse(`{"type":"object","properties":{"id":${idSchema[1]}},"required":["id"],"additionalProperties":false}`));
  schemas.set("patch_dashboard", JSON.parse(`{"type":"object","properties":{"id":${idSchema[1]},"etag":${etagSchema[1]},"patch":${mergePatchSchema[1]},"message":{"type":"string"},"widget_edits":${expand(widgetEditsSchema[1])}},"required":["id","etag"],"additionalProperties":false}`));
  for (const match of (discoverySource + "\n" + operationsSource).matchAll(/\bName:\s*"([^"]+)"(?:(?!\bName:\s*")[\s\S])*?\bInputSchema:\s*json\.RawMessage\((`[\s\S]+?`)\)/g)) {
    schemas.set(match[1], JSON.parse(expand(match[2])));
  }

  assert.equal(schemas.get("query_metrics").properties.step_seconds.type, "number");
  assert.equal(schemas.get("query_metrics").properties.instant.type, "boolean");
  assert.ok(!Object.hasOwn(schemas.get("query_logs").properties, "step_seconds"));
  assert.equal(schemas.get("query_dashboard").properties.range.type, "string");
  assert.equal(schemas.get("render_dashboard").properties.range.type, "string");

  const validateSkillExamples = (skillText: string, skillLabel: string, minBlocks: number) => {
    const examples = [...skillText.matchAll(/```json\n([\s\S]*?)\n```/g)];
    assert.ok(examples.length >= minBlocks, `${skillLabel} must include at least ${minBlocks} JSON examples`);
    for (const [, raw] of examples) {
      for (const line of raw.split("\n").filter((entry) => entry.trim() !== "")) {
        const { tool, arguments: args } = JSON.parse(line), schema = schemas.get(tool);
        assert.ok(schema, `${skillLabel}: ${tool} must exist in gateway schemas`);
        for (const name of schema.required ?? []) assert.ok(Object.hasOwn(args, name), `${skillLabel}: ${tool} missing required ${name}`);
        for (const [name, value] of Object.entries(args)) {
          assert.ok(Object.hasOwn(schema.properties, name), `${skillLabel}: ${tool}.${name} must exist`);
          const field = schema.properties[name];
          if (field.anyOf) {
            assert.ok(field.anyOf.some((variant: any) => variant.const === value ||
              (variant.type === "integer" && Number.isInteger(value) && (value as number) >= variant.minimum && (value as number) <= variant.maximum)));
          } else if (field.type === "array") {
            assert.ok(Array.isArray(value));
          } else if (field.type) {
            assert.equal(typeof value, field.type === "integer" ? "number" : field.type);
          }
          if (field.enum !== undefined) assert.ok(field.enum.includes(value), `${skillLabel}: ${tool}.${name} value ${value} not in enum`);
          if (field.maximum !== undefined) assert.ok((value as number) <= field.maximum);
          if (field.minimum !== undefined) assert.ok((value as number) >= field.minimum);
        }
      }
    }
  };

  const skill = await readFile(new URL("skills/paprika-observe/SKILL.md", plugin), "utf8");
  validateSkillExamples(skill, "paprika-observe/SKILL.md", 4);

  const dashboardsSkill = await readFile(new URL("skills/paprika-dashboards/SKILL.md", plugin), "utf8");
  validateSkillExamples(dashboardsSkill, "paprika-dashboards/SKILL.md", 3);
  for (const ref of ["chart-families.md", "patching-and-styling.md", "rich-chart-recipes.md", "troubleshooting-signals.md"]) {
    assert.match(dashboardsSkill, new RegExp(`references/${ref.replace(".", "\\.")}`));
    const content = await readFile(new URL(`skills/paprika-dashboards/references/${ref}`, plugin), "utf8");
    assert.ok(content.length > 200, `${ref} must be populated`);
  }
  assert.match(skill, /native OAuth/);
  assert.match(skill, /only when the user asks to connect or install that exact endpoint/);
  assert.match(skill, /offline; it does not test backend connectivity/);
  assert.match(skill, /do not invent pagination/);
  assert.match(skill, /Empty successful results/);
  assert.match(skill, /paprika:insights:write/);
  assert.match(skill, /refresh cannot add authoring/);
  assert.match(skill, /exact\s+ETag/);
  assert.match(skill, /never silently overwrite/);
  assert.match(skill, /retaining unsaved local/);
  assert.match(skill, /structuredContent.*authoritative/);
  assert.match(skill, /state.*data availability, never service health/);
  assert.match(skill, /Overrides apply only to this call, never to saved defaults/);
});


test("Observe consent renders only requested scopes and keeps legacy requests read-only", async () => {
  const source = await readFile(new URL("internal/observabilitygateway/consent.go", root), "utf8");
  const start = source.indexOf("function returnPlace(address) {");
  const end = source.indexOf("function checkedScopes()", start);
  assert.ok(start > 0 && end > start);
  for (const requested of ["", "paprika:observe", "paprika:observe paprika:insights:write"]) {
    function element() {
      return { children: [] as any[], textContent: "", type: "", name: "", value: "", checked: false,
        appendChild(child: any) { this.children.push(child); }, addEventListener() {}, setAttribute() {} };
    }
    const nodes = new Map<string, ReturnType<typeof element>>();
    const get = (id: string) => { if (!nodes.has(id)) nodes.set(id, element()); return nodes.get(id)!; };
    const statusEl = { textContent: "Loading the request…" };
    const railEl = { hidden: false };
    runInNewContext(source.slice(start, end) + "\nrender(rec);", {
      rec: { client_id: "<script>untrusted-client</script>", scope: requested }, consentEl: { hidden: true }, statusEl, railEl,
      document: { createElement: element, createTextNode: (textContent: string) => ({ textContent }), getElementById: get },
      URL, consoleToken: () => "", tokenPayload: () => null,
      renderHead(title: string, say: string) { get("title").textContent = title; get("say").textContent = say; },
      checkedScopes: () => get("scopes").children.map(label => label.children[0]).filter(box => box.checked).map(box => box.value),
    });
    // The request is on screen, so the waiting line and the rail are gone.
    assert.equal(statusEl.textContent, "");
    assert.equal(railEl.hidden, true);
    const checkboxes = get("scopes").children.map(label => label.children[0]);
    assert.deepEqual(checkboxes.map(box => box.value), requested ? requested.split(" ") : ["paprika:observe"]);
    assert.ok(checkboxes.every(box => box.checked));
    const words = get("scopes").children.map(label => label.children.map((child: any) => child.textContent).join(" "));
    if (requested.includes("paprika:insights:write")) {
      assert.match(words[1], /^ ?Make dashboards And change them, and saved searches/);
      assert.match(words[1], /Never sources or applications\./);
    } else {
      assert.equal(words.length, 1);
      assert.match(get("access-description").textContent, /It can only read/);
    }
    assert.equal(get("client-line").children[0].textContent, "<script>untrusted-client</script>");
  }
});
