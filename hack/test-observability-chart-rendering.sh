#!/usr/bin/env bash
# Render-only gateway boundary checks; synthetic config and Secret references.
set -euo pipefail
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cat > "$work/values.yaml" <<'YAML'
deploymentMode: split
mcp:
  enabled: true
  publicURL: https://paprika.example.test
  oauth:
    clientId: synthetic-render-client
    redirectUris: [http://localhost:8791/callback]
auth:
  enabled: true
apiServer:
  extraEnv:
    - name: PAPRIKA_AUTH_TOKEN_SECRET
      valueFrom:
        secretKeyRef: {name: preexisting-auth, key: token-secret}
observabilityGateway:
  enabled: true
  serviceAccountName: preapproved-observe-reader
  discovery: {enabled: false}
  image:
    repository: ghcr.io/paprikacd/paprika@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
    tag: ""
  extraEnv:
    - name: PAPRIKA_AUTH_TOKEN_SECRET
      valueFrom:
        secretKeyRef: {name: preexisting-auth, key: token-secret}
  additionalEgress:
    - to:
        - namespaceSelector:
            matchLabels: {kubernetes.io/metadata.name: monitoring}
          podSelector:
            matchLabels: {app: prometheus}
      ports: [{protocol: TCP, port: 9090}]
networkPolicy:
  enabled: true
YAML
render() { helm template paprika "$root/charts/chart" -n paprika-system -f "$work/values.yaml" "$@"; }
# The release controller applies workload NetworkPolicies (including the metrics
# gateway's boundary). Network isolation must not make a managed release fail
# because its applying identity lacks the exact policy lifecycle permissions.
for scope in false true; do
  render --set rbac.namespaced="$scope" --show-only templates/rbac/manager-role.yaml > "$work/manager-role-$scope.yaml"
  render --set rbac.namespaced="$scope" --show-only templates/rbac/manager-rolebinding.yaml > "$work/manager-binding-$scope.yaml"
  render --set rbac.namespaced="$scope" --show-only templates/manager/manager.yaml > "$work/manager-deployment-$scope.yaml"
done
python3 - "$root" "$work" <<'PY'
import pathlib, re, sys
root, work = map(pathlib.Path, sys.argv[1:])

def networking_rule(text):
    # Parse only the block-list RBAC shape emitted by this chart/controller-gen,
    # using the standard library just like the other render checks in this file.
    def field(block, name):
        match = re.search(r'(?m)^(?:- |  )' + name + r':\n((?:  - .+\n)+)', block)
        return {line[4:].strip().strip('"\'') for line in match[1].splitlines()} if match else set()
    rules = []
    for block in re.findall(r'(?ms)^- apiGroups:\n.*?(?=^- apiGroups:|\Z)', text):
        groups = field(block, 'apiGroups')
        if groups & {'networking.k8s.io', '*'}:
            rules.append({name: field(block, name) for name in ('apiGroups', 'resources', 'verbs', 'resourceNames')})
    assert len(rules) == 1, 'Controller must have one explicit networking rule, without wildcard API grants'
    expected = {
        'apiGroups': {'networking.k8s.io'},
        'resources': {'ingresses', 'networkpolicies'},
        'verbs': {'create', 'delete', 'get', 'list', 'patch', 'update', 'watch'},
        'resourceNames': set(),
    }
    assert rules[0] == expected, 'Controller networking permissions must include the exact NetworkPolicy lifecycle, without wildcard expansion: ' + repr(rules[0])
    return rules[0]

def telemetry_rules(text):
    expected = {
        ('', 'nodes/proxy'): {'get'},
        ('', 'replicationcontrollers'): {'get', 'list', 'watch'},
        ('apps', 'daemonsets'): {'get', 'list', 'watch'},
        ('autoscaling', 'horizontalpodautoscalers'): {'get', 'list', 'watch'},
    }
    def field(block, name):
        match = re.search(r'(?m)^(?:- |  )' + name + r':\n((?:  - .+\n)+)', block)
        return {line[4:].strip().strip('"\'') for line in match[1].splitlines()} if match else set()
    found = {key: set() for key in expected}
    for block in re.findall(r'(?ms)^- apiGroups:\n.*?(?=^- apiGroups:|\Z)', text):
        groups, resources = field(block, 'apiGroups'), field(block, 'resources')
        for key in expected:
            if key[0] in groups and key[1] in resources:
                assert not field(block, 'resourceNames'), 'Collector discovery needs all matching resources'
                found[key] |= field(block, 'verbs')
    assert found == expected, 'Telemetry delegation must grant only the exact required reads: ' + repr(found)
    return found

generated_telemetry = telemetry_rules((root / 'config/rbac/role.yaml').read_text())

generated = networking_rule((root / 'config/rbac/role.yaml').read_text())
for namespaced in (False, True):
    suffix = str(namespaced).lower()
    role = (work / f'manager-role-{suffix}.yaml').read_text()
    binding = (work / f'manager-binding-{suffix}.yaml').read_text()
    deployment = (work / f'manager-deployment-{suffix}.yaml').read_text()
    assert networking_rule(role) == generated, 'Rendered and generated controller permissions differ'
    assert telemetry_rules(role) == generated_telemetry, 'Rendered and generated telemetry delegation differ'
    kind = 'Role' if namespaced else 'ClusterRole'
    assert re.search(r'^kind: ' + kind + r'$', role, re.M)
    assert re.search(r'^kind: ' + kind + r'Binding$', binding, re.M)
    name = re.search(r'^  name: (\S+)$', role, re.M)[1]
    role_ref = re.search(r'(?ms)^roleRef:\n(.*?)(?=^subjects:)', binding)[1]
    assert re.search(r'^  apiGroup: rbac.authorization.k8s.io$', role_ref, re.M)
    assert re.search(r'^  kind: ' + kind + r'$', role_ref, re.M)
    assert re.search(r'^  name: ' + re.escape(name) + r'$', role_ref, re.M)
    accounts = re.findall(r'^\s+serviceAccountName: (\S+)$', deployment, re.M)
    assert len(accounts) == 1, 'Expected one applying controller identity'
    subjects = binding.split('\nsubjects:\n', 1)[1].strip()
    assert subjects == '- kind: ServiceAccount\n  name: ' + accounts[0] + '\n  namespace: paprika-system', 'Controller role must bind only the deployed controller ServiceAccount'
    if namespaced:
        assert '  namespace: paprika-system\n' in role and '  namespace: paprika-system\n' in binding.split('\nroleRef:', 1)[0]
print('Controller NetworkPolicy permissions, generated-role equivalence and scoped ServiceAccount bindings passed.')
PY
render --show-only templates/mcp-client-registries.yaml > "$work/client-registries.yaml"
python3 - "$work/client-registries.yaml" <<'PY'
import pathlib, re, sys
text = pathlib.Path(sys.argv[1]).read_text()
documents = [doc for doc in text.split('\n---') if 'kind:' in doc]
assert len(documents) == 6, 'fleet and observe need separate ConfigMap/Role/RoleBinding triples'
registries = {}
for doc in documents:
    kind = re.search(r'^kind: (\S+)$', doc, re.M).group(1)
    name = re.search(r'^  name: (\S+)$', doc, re.M).group(1)
    assert '  namespace: paprika-system' in doc
    registries.setdefault(kind, []).append(name)
    if kind == 'ConfigMap':
        assert 'helm.sh/resource-policy: keep' in doc
        resource = re.search(r'^  resource: "([^"]+)"$', doc, re.M).group(1)
        assert resource == 'https://paprika.example.test' + ('/observe/mcp' if 'observe' in name else '/mcp')
    elif kind == 'Role':
        assert 'resources: [configmaps]' in doc
        assert f'resourceNames: ["{name}"]' in doc
        assert 'verbs: [get, update]' in doc
        assert '*' not in doc and 'secrets' not in doc
    elif kind == 'RoleBinding' and 'observe' in name:
        assert 'name: preapproved-observe-reader' in doc
assert sorted(registries['ConfigMap']) == sorted(registries['Role']) == sorted(registries['RoleBinding'])
assert len(set(registries['ConfigMap'])) == 2
PY
render --set mcp.oauth.persistClients=false > "$work/ephemeral-clients.yaml"
if grep -Eq -- '--mcp-client-registry-|component: mcp-client-registry' "$work/ephemeral-clients.yaml"; then
  echo 'Explicit process-local client registration unexpectedly installed durable storage' >&2; exit 1
fi
render --set mcp.oauth.persistSessions=true --set observabilityGateway.persistSessions=true --show-only templates/mcp-sessions.yaml > "$work/session-stores.yaml"
python3 - "$work/session-stores.yaml" <<'PY'
import base64, pathlib, re, sys
text = pathlib.Path(sys.argv[1]).read_text()
documents = [doc for doc in text.split('\n---') if 'kind:' in doc]
assert len(documents) == 9, 'fleet, observe and shared identities need separate Secret/Role/RoleBinding triples'
stores = {}
for doc in documents:
    kind = re.search(r'^kind: (\S+)$', doc, re.M).group(1)
    name = re.search(r'^  name: (\S+)$', doc, re.M).group(1)
    assert '  namespace: paprika-system' in doc
    stores.setdefault(kind, []).append(name)
    if kind == 'Secret':
        assert 'helm.sh/hook: pre-install,pre-upgrade' in doc
        assert 'helm.sh/resource-policy: keep' in doc
        encoded = re.search(r'^  resource: "([^"]+)"$', doc, re.M).group(1)
        resource = base64.b64decode(encoded).decode()
        path = '/mcp-identities' if 'identities' in name else '/observe/mcp' if 'observe' in name else '/mcp'
        assert resource == 'https://paprika.example.test' + path
        assert 'entry.' not in doc and 'canary:' not in doc
    elif kind == 'Role':
        assert 'resources: [secrets]' in doc
        assert f'resourceNames: ["{name}"]' in doc
        assert 'verbs: [get, update]' in doc and '*' not in doc
    elif kind == 'RoleBinding' and 'observe' in name:
        assert 'name: preapproved-observe-reader' in doc
    elif kind == 'RoleBinding' and 'identities' in name:
        accounts = set(re.findall(r'(?m)^  - kind: ServiceAccount\n    name: (\S+)$', doc))
        assert len(accounts) == 2 and 'preapproved-observe-reader' in accounts, 'the API server and gateway share identities'
assert sorted(stores['Secret']) == sorted(stores['Role']) == sorted(stores['RoleBinding'])
assert len(set(stores['Secret'])) == 3
PY
helm lint "$root/charts/mcp-session-store" --set secretName=observe-sessions \
  --set resource=https://paprika.example.test/observe/mcp --set serviceAccount=preapproved-observe-reader >/dev/null
helm template standalone "$root/charts/mcp-session-store" -n paprika-system \
  --set secretName=observe-sessions --set resource=https://paprika.example.test/observe/mcp \
  --set serviceAccount=preapproved-observe-reader > "$work/standalone-session-store.yaml"
python3 - "$work/standalone-session-store.yaml" <<'PY'
import base64, pathlib, re, sys
text = pathlib.Path(sys.argv[1]).read_text()
documents = [doc for doc in text.split('\n---') if 'kind:' in doc]
assert sorted(re.search(r'^kind: (\S+)$', doc, re.M).group(1) for doc in documents) == ['Role', 'RoleBinding', 'Secret']
for doc in documents:
    assert '  namespace: paprika-system' in doc
    if re.search(r'^kind: Secret$', doc, re.M):
        assert 'helm.sh/hook: pre-install,pre-upgrade' in doc and 'helm.sh/resource-policy: keep' in doc
        assert base64.b64decode(re.search(r'^  resource: "([^"]+)"$', doc, re.M).group(1)).decode() == 'https://paprika.example.test/observe/mcp'
    elif re.search(r'^kind: Role$', doc, re.M):
        assert 'resources: [secrets]' in doc and 'resourceNames: ["observe-sessions"]' in doc
        assert 'verbs: [get, update]' in doc and '*' not in doc
    else:
        assert 'name: preapproved-observe-reader' in doc
PY
if helm template standalone "$root/charts/mcp-session-store" -n paprika-system >/dev/null 2>&1; then
  echo 'Standalone session storage unexpectedly accepted incomplete configuration' >&2; exit 1
fi
render --set observabilityGateway.persistSessions=true --show-only templates/observability-gateway/deployment.yaml > "$work/session-deployment.yaml"
grep -Eq -- '--mcp-session-secret=paprika-observe-mcp-sessions$' "$work/session-deployment.yaml"
grep -Eq -- '--mcp-session-namespace=paprika-system$' "$work/session-deployment.yaml"
render --set observabilityGateway.persistSessions=true --show-only templates/api-server/deployment.yaml > "$work/fleet-unmodified.yaml"
if grep -q -- '--mcp-session-' "$work/fleet-unmodified.yaml"; then
  echo 'Observe session persistence unexpectedly changed fleet authentication' >&2; exit 1
fi
render --set mcp.oauth.persistSessions=true --show-only templates/observability-gateway/deployment.yaml > "$work/observe-unmodified.yaml"
if grep -q -- '--mcp-session-' "$work/observe-unmodified.yaml"; then
  echo 'Fleet session persistence unexpectedly changed Observe authentication' >&2; exit 1
fi
# One address for both surfaces is a choice: off unless asked for, and only with a gateway behind it.
if grep -q -- '--mcp-include-signals' "$work/fleet-unmodified.yaml"; then
  echo 'The fleet surface unexpectedly offers signals by default' >&2; exit 1
fi
render --set mcp.includeSignals=true --show-only templates/api-server/deployment.yaml > "$work/one-address.yaml"
grep -Eq -- '--mcp-include-signals=true$' "$work/one-address.yaml"
grep -q 'name: PAPRIKA_OBSERVABILITY_GATEWAY_ADDR' "$work/one-address.yaml"
if render --set mcp.includeSignals=true --set observabilityGateway.enabled=false >/dev/null 2>&1; then
  echo 'mcp.includeSignals unexpectedly rendered without the observability gateway' >&2; exit 1
fi
# Either surface persisting its grants needs the sign-ins the API server records.
for rendered in "$work/session-deployment.yaml" "$work/fleet-unmodified.yaml" "$work/observe-unmodified.yaml"; do
  grep -Eq -- '--mcp-identity-secret=paprika-mcp-identities$' "$rendered"
  grep -Eq -- '--mcp-identity-namespace=paprika-system$' "$rendered"
  grep -Eq -- '--mcp-sign-in-max-age=168h$' "$rendered"
done
# Both servers save what roles would refuse to one list, only while they report it.
report=(--set auth.enabled=true --set auth.authorization.mode=report)
for template in api-server observability-gateway; do
  render "${report[@]}" --show-only "templates/$template/deployment.yaml" > "$work/report-$template.yaml"
  grep -A1 'name: PAPRIKA_AUTH_REPORT_CONFIGMAP$' "$work/report-$template.yaml" | grep -q 'value: paprika-access-report$'
  grep -A1 'name: PAPRIKA_AUTH_REPORT_NAMESPACE$' "$work/report-$template.yaml" | grep -q 'value: paprika-system$'
done
render "${report[@]}" --show-only templates/access-report.yaml > "$work/access-report.yaml"
grep -q 'resourceNames: \["paprika-access-report"\]$' "$work/access-report.yaml"
grep -q 'name: preapproved-observe-reader$' "$work/access-report.yaml"
if grep -q '^data:' "$work/access-report.yaml"; then
  echo 'An upgrade would replace what the servers saved' >&2; exit 1
fi
render --set auth.enabled=true > "$work/no-report.yaml"
if grep -q 'access-report\|PAPRIKA_AUTH_REPORT' "$work/no-report.yaml"; then
  echo 'The access report rendered without auth.authorization.mode=report' >&2; exit 1
fi
render > "$work/ephemeral-sessions.yaml"
if grep -Eq -- '--mcp-session-secret=|--mcp-session-namespace=|--mcp-identity-secret=' "$work/ephemeral-sessions.yaml"; then
  echo 'Session persistence unexpectedly enabled without an explicit opt-in' >&2; exit 1
fi
render --show-only templates/observability-gateway/deployment.yaml > "$work/deployment.yaml"
grep -Eq -- '--mcp-client-registry-configmap=paprika-observe-mcp-clients$' "$work/deployment.yaml"
grep -Eq -- '--mcp-client-registry-namespace=paprika-system$' "$work/deployment.yaml"
render --show-only templates/api-server/deployment.yaml > "$work/fleet-deployment.yaml"
grep -Eq -- '--mcp-client-registry-configmap=paprika-mcp-clients$' "$work/fleet-deployment.yaml"
grep -Eq -- '--mcp-client-registry-namespace=paprika-system$' "$work/fleet-deployment.yaml"
grep -Eq -- '--observability-discovery-enabled=false' "$work/deployment.yaml"
grep -Eq 'serviceAccountName: preapproved-observe-reader$' "$work/deployment.yaml"
grep -Eq 'image: "ghcr.io/paprikacd/paprika@sha256:a{64}"$' "$work/deployment.yaml"
grep -Eq 'name: preexisting-auth$' "$work/deployment.yaml"
grep -Eq -- '--mcp-oauth-client-id=synthetic-render-client$' "$work/deployment.yaml"
grep -Eq -- '--mcp-oauth-redirect-uris=http://localhost:8791/callback$' "$work/deployment.yaml"
if grep -Eq '^kind: (Secret|ServiceAccount|Role|RoleBinding|ClusterRole|ClusterRoleBinding)$' "$work/deployment.yaml"; then
  echo 'Custom identity must not implicitly grant permissions' >&2; exit 1
fi
if grep -Fq 'PAPRIKA_AUTH_RBAC_RULES' "$work/deployment.yaml"; then
  echo 'Empty default auth.rbac unexpectedly installed application permissions' >&2; exit 1
fi
cat > "$work/rbac.yaml" <<'YAML'
auth:
  rbac:
    - subjects: [fixture-observe-subject]
      actions: [read]
      resources: [observabilityproviders]
      namespaces: [paprika-system]
YAML
render -f "$work/rbac.yaml" --show-only templates/observability-gateway/deployment.yaml > "$work/rbac-deployment.yaml"
python3 - "$work/rbac-deployment.yaml" <<'PY'
import json, pathlib, re, sys
manifest = pathlib.Path(sys.argv[1]).read_text()
values = re.findall(r'^        - name: PAPRIKA_AUTH_RBAC_RULES\n          value: (.+)$', manifest, re.M)
assert len(values) == 1
assert json.loads(json.loads(values[0])) == [{"subjects": ["fixture-observe-subject"], "actions": ["read"], "resources": ["observabilityproviders"], "namespaces": ["paprika-system"]}]
assert re.findall(r'^kind: (\S+)$', manifest, re.M) == ["Deployment"]
assert "configMapKeyRef:" not in manifest
PY
cat > "$work/manual-rbac.yaml" <<'YAML'
observabilityGateway:
  extraEnv:
    - name: PAPRIKA_AUTH_TOKEN_SECRET
      valueFrom:
        secretKeyRef: {name: preexisting-auth, key: token-secret}
    - name: PAPRIKA_AUTH_RBAC_RULES
      value: '[{"subjects":["manual-observe-subject"],"actions":["read"],"resources":["observabilityproviders"],"namespaces":["paprika-system"]}]'
YAML
render -f "$work/manual-rbac.yaml" --show-only templates/observability-gateway/deployment.yaml > "$work/manual-rbac-deployment.yaml"
[[ $(grep -c 'name: PAPRIKA_AUTH_RBAC_RULES$' "$work/manual-rbac-deployment.yaml") -eq 1 ]]
grep -Fq 'manual-observe-subject' "$work/manual-rbac-deployment.yaml"
if render -f "$work/manual-rbac.yaml" -f "$work/rbac.yaml" > "$work/duplicate-rbac-error" 2>&1; then
  echo 'Duplicate application RBAC settings unexpectedly rendered' >&2; exit 1
fi
grep -Fq 'must not be set in observabilityGateway.extraEnv when auth.rbac is configured' "$work/duplicate-rbac-error"
cat > "$work/dcr-only.yaml" <<'YAML'
mcp:
  enabled: false
  oauth:
    clientId: ""
    redirectUris: []
YAML
# Render the whole chart: a standalone gateway must not enable the fleet MCP
# surface or register a static client in either Deployment.
render -f "$work/dcr-only.yaml" > "$work/dcr-only-chart.yaml"
grep -Eq -- '--mode=observability-gateway$' "$work/dcr-only-chart.yaml"
if grep -Eq -- '--mcp-enabled=true|--mcp-oauth-(client-id|redirect-uris)=' "$work/dcr-only-chart.yaml"; then
  echo 'DCR-only gateway unexpectedly enabled fleet MCP or configured a static OAuth client' >&2; exit 1
fi
for partial in 'clientId: ""' 'redirectUris: []'; do
  printf 'mcp:\n  enabled: false\n  oauth:\n    %s\n' "$partial" > "$work/partial-oauth.yaml"
  if render -f "$work/partial-oauth.yaml" > "$work/partial-oauth-error" 2>&1; then
    echo 'Partial static OAuth client configuration unexpectedly rendered' >&2; exit 1
  fi
  grep -Fq 'must both be configured or both omitted' "$work/partial-oauth-error"
done
render --show-only templates/observability-gateway/httproute.yaml --set observabilityGateway.ingress.enabled=true --set apiServer.ingress.gateway.hostname=paprika.example.test --set apiServer.ingress.gateway.gatewayRef.name=preexisting-gateway --set apiServer.ingress.gateway.gatewayRef.namespace=paprika-system --set apiServer.ingress.gateway.gatewayRef.sectionName=https > "$work/route.yaml"
grep -Eq '^    sectionName: "https"$' "$work/route.yaml"
for path in /observe /.well-known/oauth-authorization-server/observe /.well-known/oauth-protected-resource/observe/mcp; do
  grep -Fq "value: $path" "$work/route.yaml"
done
render --show-only templates/networkpolicy/observability-gateway.yaml > "$work/policy.yaml"
grep -Eq 'port: 9090' "$work/policy.yaml"
grep -Eq 'kubernetes.io/metadata.name: monitoring' "$work/policy.yaml"
grep -Eq 'app: prometheus' "$work/policy.yaml"
render --set observabilityGateway.additionalEgress=null --show-only templates/networkpolicy/observability-gateway.yaml > "$work/default-policy.yaml"
if grep -Eq 'port: 9090' "$work/default-policy.yaml"; then
  echo 'Unapproved nonstandard backend egress appeared' >&2; exit 1
fi
if grep -Eq 'PAPRIKA_OBSERVE_RENDER|name: dashboard-renderer' "$work/deployment.yaml" || grep -Eq 'port: 3000' "$work/default-policy.yaml"; then
  echo 'Browser renderer or UI egress unexpectedly enabled by default' >&2; exit 1
fi
cat > "$work/renderer.yaml" <<'YAML'
observabilityGateway:
  renderWorker:
    enabled: true
    image: ghcr.io/paprikacd/paprika-render-worker@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
    secretName: dedicated-renderer-secret
    secretKey: secret
    uiOrigin: http://paprika-api-server.paprika-system.svc.cluster.local:3000
YAML
render -f "$work/renderer.yaml" --show-only templates/observability-gateway/deployment.yaml > "$work/renderer-deployment.yaml"
render -f "$work/renderer.yaml" --show-only templates/networkpolicy/observability-gateway.yaml > "$work/renderer-policy.yaml"
python3 - "$work" <<'PY'
import pathlib, re, sys
work = pathlib.Path(sys.argv[1])
deployment = (work / 'renderer-deployment.yaml').read_text()
policy = (work / 'renderer-policy.yaml').read_text()
assert deployment.count('name: "dedicated-renderer-secret"') == 2, 'Gateway and worker must share only the dedicated Secret reference'
assert 'value: http://127.0.0.1:9081/render' in deployment
assert 'value: "http://paprika-api-server.paprika-system.svc.cluster.local:3000"' in deployment
assert 'image: "ghcr.io/paprikacd/paprika-render-worker@sha256:' + 'b' * 64 + '"' in deployment
worker = deployment.split('      - name: dashboard-renderer\n', 1)[1].split('      serviceAccountName:', 1)[0]
for boundary in ('runAsNonRoot: true', 'runAsUser: 1000', 'readOnlyRootFilesystem: true', 'allowPrivilegeEscalation: false', 'drop: [ALL]', 'type: RuntimeDefault', 'mountPath: /tmp'):
    assert boundary in worker, boundary
assert 'containerPort:' not in worker and '\n        ports:' not in worker
assert re.search(r'app.kubernetes.io/instance: paprika\n\s+app.kubernetes.io/component: api-server\n\s+ports:\n\s+- protocol: TCP\n\s+port: 3000', policy), 'Renderer egress must target only this release API server on its UI port'
assert 'port: 9081' not in policy, 'Worker must remain loopback only'
print('Browser renderer default, immutable image, Secret, isolation and exact UI egress checks passed.')
PY
for invalid in observabilityGateway.renderWorker.image=ghcr.io/paprikacd/paprika-render-worker:latest observabilityGateway.renderWorker.secretName=; do
  if render -f "$work/renderer.yaml" --set "$invalid" > "$work/renderer-invalid.yaml" 2>&1; then
    echo "Unsafe browser renderer configuration unexpectedly rendered: $invalid" >&2; exit 1
  fi
done
for invalid in auth.enabled=false mcp.publicURL= deploymentMode=monolith observabilityGateway.replicas=2 observabilityGateway.hpa.enabled=true observabilityGateway.strategy.type=RollingUpdate; do
  if render -f "$work/dcr-only.yaml" --set "$invalid" > "$work/invalid.yaml" 2>&1; then
    echo "Unsafe gateway configuration unexpectedly rendered: $invalid" >&2; exit 1
  fi
done
python3 - "$root" "$work" <<'PY'
import hashlib, json, pathlib, re, ssl, subprocess, sys
root, work = map(pathlib.Path, sys.argv[1:])
certificate = '-----BEGIN CERTIFICATE-----\nQUJD\n-----END CERTIFICATE-----\n'
def render_ca(overlay, success=True, omega=False):
    values = work / 'ca-values.json'
    values.write_text(json.dumps(overlay))
    command = ['helm', 'template', 'paprika', str(root / 'charts/chart'), '-n', 'paprika-system']
    if omega:
        for path in ('deploy/test-values.yaml', 'deploy/omega-values.yaml', 'deploy/insights-omega-values.yaml'):
            command += ['-f', str(root / path)]
    else:
        command += ['-f', str(work / 'values.yaml')]
    result = subprocess.run(command + ['-f', str(values)], capture_output=True, text=True)
    assert (result.returncode == 0) == success, result.stderr or 'Expected CA configuration rejection'
    return result.stdout
def configured(certs=None, **values):
    return {'observabilityGateway': {'additionalCACertificates': certs or {'trusted.crt': certificate}, **values}}
def checksum(text):
    values = re.findall(r'checksum/additional-ca-certificates: "([0-9a-f]{64})"', text)
    assert len(values) == 1
    return values[0]
plain = render_ca({})
for marker in ('SSL_CERT_DIR', 'additional-ca-certificates', 'name: paprika-observability-ca'):
    assert marker not in plain, 'Default gateway trust unexpectedly changed'
rendered = render_ca(configured())
assert rendered.count('name: SSL_CERT_DIR') == 1
assert 'value: /etc/ssl/certs:/etc/pki/tls/certs:/etc/paprika/additional-ca-certificates' in rendered
assert 'SSL_CERT_FILE' not in rendered, 'Default system certificate file must remain available'
assert re.search(r'- name: observability-ca\n\s+mountPath: /etc/paprika/additional-ca-certificates\n\s+readOnly: true', rendered)
assert re.search(r'- name: observability-ca\n\s+configMap:\n\s+name: paprika-observability-ca', rendered)
assert '"trusted.crt": |\n    -----BEGIN CERTIFICATE-----' in rendered
assert checksum(rendered) == checksum(render_ca(configured())), 'CA checksum is not deterministic'
changed = {'trusted.crt': certificate.replace('QUJD', 'REVG')}
assert checksum(rendered) != checksum(render_ca(configured(changed))), 'CA content update must roll the gateway'
assert checksum(rendered) != checksum(render_ca(configured({'renamed.pem': certificate}))), 'CA filename update must roll the gateway'
multiple = render_ca(configured({'one.crt': certificate, 'two.pem': certificate}))
assert '"one.crt": |' in multiple and '"two.pem": |' in multiple
for disabled in ({'observabilityGateway': {'enabled': False, 'additionalCACertificates': {'trusted.crt': certificate}}}, {'observabilityGateway': {'additionalCACertificates': None}}):
    output = render_ca(disabled)
    assert 'SSL_CERT_DIR' not in output and 'additional-ca-certificates' not in output
environment = [{'name': 'PAPRIKA_AUTH_TOKEN_SECRET', 'valueFrom': {'secretKeyRef': {'name': 'preexisting-auth', 'key': 'token-secret'}}}, {'name': 'SSL_CERT_DIR', 'value': '/custom/trust'}]
render_ca(configured(extraEnv=environment), success=False)
assert re.search(r'value: "?/custom/trust"?', render_ca({'observabilityGateway': {'extraEnv': environment}}))
render_ca(configured(extraVolumes=[{'name': 'observability-ca', 'emptyDir': {}}]), success=False)
render_ca(configured(extraVolumeMounts=[{'name': 'observability-ca', 'mountPath': '/other'}]), success=False)
render_ca(configured(extraVolumeMounts=[{'name': 'other', 'mountPath': '/etc/paprika/additional-ca-certificates'}]), success=False)
combined = configured(extraVolumes=[{'name': 'fixture-data', 'emptyDir': {}}], extraVolumeMounts=[{'name': 'fixture-data', 'mountPath': '/fixture-data'}])
combined['mtls'] = {'enabled': True}
output = render_ca(combined)
assert 'name: fixture-data' in output and 'name: mtls-cert' in output and 'name: observability-ca' in output
for invalid in ('not-a-map', ['not-a-map'], {'../escape.crt': certificate}, {'.hidden.crt': certificate}, {'private.key': certificate}, {'trusted.crt': 123}, {'trusted.crt': '-----BEGIN PRIVATE KEY-----\nQUJD\n-----END PRIVATE KEY-----'}, {'trusted.crt': certificate + 'unexpected suffix'}, {f'ca-{i}.crt': certificate for i in range(17)}, {'trusted.crt': certificate.replace('QUJD', 'A' * 32768)}):
    render_ca({'observabilityGateway': {'additionalCACertificates': invalid}}, success=False)
omega = render_ca({}, omega=True)
public_ca = re.search(r'  "supabase-prod-ca-2021.crt": \|\n((?:    .+\n)+)', omega).group(1)
public_ca = '\n'.join(line[4:] for line in public_ca.splitlines()) + '\n'
assert hashlib.sha256(ssl.PEM_cert_to_DER_cert(public_ca)).hexdigest() == '807025ad50d4ed219d2c9c7d299c004f824eb00cf7f65afef607d07b72e6cafa', 'Omega public CA fingerprint changed without review'
assert 'SSL_CERT_FILE' not in omega
checksum(omega)
telemetry_env = r'(?m)^\s*- name: PAPRIKA_APP_TELEMETRY\n\s+value: (.+)$'
assert 'PAPRIKA_APP_TELEMETRY' not in plain
(telemetry,) = re.findall(telemetry_env, omega)
config = json.loads(json.loads(telemetry))
assert config['issuer'] == 'deephost-production'
assert config['metricsProvider'] == 'deephost/deephost-prometheus'
assert config['logsProvider'] == 'deephost/deephost-loki'
assert config['restrictDirectQueries'] is True
assert set(config['publicKeys']) == {'deephost-2026-11'}
assert config['publicKeys']['deephost-2026-11'].startswith('-----BEGIN PUBLIC KEY-----\n')
print('Observability CA defaults, mounting, checksum, conflicts, validation and Omega fingerprint checks passed.')
PY
printf 'Observability chart auth, identity, discovery routing, egress and CA checks passed.\n'
