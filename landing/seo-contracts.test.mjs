import assert from 'node:assert/strict';
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { annotateAnalyticsLinks, buildContent, readManifest, siteURL } from './build-content.mjs';

test('SEO pillar hub, comparisons, tools, examples, robots.txt, and sitemap contracts hold', () => {
  const destination = mkdtempSync(join(tmpdir(), 'paprika-seo-contracts-'));
  try {
    writeFileSync(join(destination, 'index.html'), readFileSync(new URL('index.html', import.meta.url), 'utf8'));
    buildContent(destination);
    const manifest = readManifest();

    // Comparisons manifest completeness (#249)
    assert.equal(manifest.comparisons.length, 6, 'Expected 6 evidence-backed comparison pages');
    const expectedComparisons = ['argocd', 'fluxcd', 'argo-rollouts', 'flagger', 'argocd-vs-flux', 'kubernetes-cd-tools'];
    assert.deepEqual(manifest.comparisons.map((c) => c.slug), expectedComparisons);

    // Editorial engineering articles (#248)
    for (const slug of [
      'kubernetes-deployment-strategies',
      'kubernetes-cicd-github-actions',
      'gitops-for-kubernetes-practical-guide',
      'kubernetes-canary-deployments-istio',
      'rollback-failed-kubernetes-deployment',
      'health-checks-beyond-readiness-probes',
      'multi-cluster-kubernetes-deployments',
      'debugging-stuck-kubernetes-rollouts',
      'the-case-for-monolith-platform-orchestration',
      'reducing-ttd-and-ttr-in-kubernetes-by-consolidating-navigation',
      'our-journey-building-paprika-from-gitops-operator-to-unified-control-plane',
      'platform-engineering-tool-sprawl-consolidation-playbook',
      'kubernetes-mcp-security-split-audience-oauth-rbac',
      'replacing-argocd-grafana-glue-with-release-bound-dashboards',
      'profiling-a-go-kubernetes-operator-six-pprof-passes',
      'isolated-kubernetes-sandboxes-for-ci-and-ai-agents',
      'designing-one-line-operational-console-zero-card-clutter',
      'canary-rollback-automation-gateway-api-istio-prometheus',
      'multi-cluster-ring-promotions-without-blast-radius-contagion',
      'kubernetes-drift-detection-and-safe-opt-in-pruning',
      'black-box-flight-recorder-for-kubernetes-evicted-pods',
      'kubernetes-platform-engineering-metrics-dora-ttd-ttr',
      'single-binary-modular-monolith-vs-helm-operator-sprawl',
      'migrating-from-argocd-argo-rollouts-grafana-to-paprika',
    ]) {
      assert.ok(manifest.posts.some((p) => p.slug === slug), `Missing blog post: ${slug}`);
      assert.ok(existsSync(join(destination, 'blog', slug, 'index.html')), `Unbuilt blog post: ${slug}`);
    }

    // Governance, interop, credibility, and measurement guides (#251, #252, #253)
    for (const slug of [
      'gitops-interoperability', 'production-credibility', 'growth-measurement', 'sandboxes',
      'architecture-overview', 'stream-and-flight-recorder', 'incident-triage-workflow',
      'rollout-strategies', 'analysis-templates', 'approval-gates', 'self-healing', 'disaster-recovery',
      'deploying-an-app', 'onboarding-a-new-app', 'migrating-from-argocd', 'rollbacks',
      'health-checks', 'auth', 'console-sessions', 'monitoring-an-app',
      'linking-dashboards', 'charts-reference', 'building-dashboards',
      'authentication-setup', 'mcp-guide',
    ]) {
      assert.ok(manifest.docs.some((d) => d.slug === slug), `Missing doc guide: ${slug}`);
      assert.ok(existsSync(join(destination, 'docs', slug, 'index.html')), `Unbuilt doc guide: ${slug}`);
    }

    // robots.txt & sitemap.xml (#247)
    const robots = readFileSync(join(destination, 'robots.txt'), 'utf8');
    assert.match(robots, /^User-agent: \*/m);
    assert.match(robots, /^Allow: \//m);
    assert.ok(robots.includes(`Sitemap: ${siteURL}sitemap.xml`));

    const sitemap = readFileSync(join(destination, 'sitemap.xml'), 'utf8');
    for (const route of ['kubernetes/', 'compare/', 'tools/', 'examples/', ...manifest.comparisons.map((c) => c.route)]) {
      assert.ok(sitemap.includes(`<loc>${siteURL}${route}</loc>`), `Sitemap missing ${route}`);
    }

    // /kubernetes/ 7-cluster pillar hub (#247, #248)
    const k8sHtml = readFileSync(join(destination, 'kubernetes/index.html'), 'utf8');
    assert.equal((k8sHtml.match(/class="pillar-card"/g) || []).length, 7, 'Expected 7 topic cluster cards on /kubernetes/');
    for (const cluster of ['Cluster 01', 'Cluster 02', 'Cluster 03', 'Cluster 04', 'Cluster 05', 'Cluster 06', 'Cluster 07']) {
      assert.ok(k8sHtml.includes(cluster), `/kubernetes/ missing ${cluster}`);
    }

    // /compare/ collection page + detail pages (#249)
    const compareIndexHtml = readFileSync(join(destination, 'compare/index.html'), 'utf8');
    const compareGraph = JSON.parse(compareIndexHtml.match(/<script type="application\/ld\+json">(.*?)<\/script>/)[1])['@graph'];
    assert.ok(compareGraph.some((node) => node['@type'] === 'CollectionPage'), '/compare/ must emit CollectionPage JSON-LD');
    assert.ok(compareGraph.some((node) => node['@type'] === 'ItemList' && node.numberOfItems === 6), '/compare/ must emit 6-item ItemList JSON-LD');
    for (const slug of expectedComparisons) {
      const detail = readFileSync(join(destination, 'compare', slug, 'index.html'), 'utf8');
      assert.ok(detail.includes('TechArticle'), `/compare/${slug}/ must emit TechArticle JSON-LD`);
      assert.ok(detail.includes('View source on GitHub'), `/compare/${slug}/ must link GitHub source`);
    }

    // /tools/ client-side interactive workbench (#250)
    const toolsHtml = readFileSync(join(destination, 'tools/index.html'), 'utf8');
    assert.ok(toolsHtml.includes('Strictly client-side execution'), '/tools/ must declare client-side privacy boundary');
    for (const id of ['tool-yaml-form', 'tool-canary-form', 'tool-diff-form', 'tool-capacity-form']) {
      assert.ok(toolsHtml.includes(`id="${id}"`), `/tools/ missing form ${id}`);
    }
    assert.ok(existsSync(join(destination, 'k8s-tools.js')), 'k8s-tools.js must be copied into staging');
    assert.ok(existsSync(join(destination, 'k8s-tools.css')), 'k8s-tools.css must be copied into staging');

    // /examples/ runnable Kind examples (#250)
    const examplesHtml = readFileSync(join(destination, 'examples/index.html'), 'utf8');
    for (const dir of ['01-kind-gitops-drift', '02-canary-istio-rollback', '03-github-actions-promote', '04-multi-cluster-recovery']) {
      assert.ok(examplesHtml.includes(dir), `/examples/ missing ${dir}`);
    }
    assert.ok(examplesHtml.includes('verify-examples.mjs'), '/examples/ must reference CI verifier');

    // Analytics intent tagging for compare & tools links (#253)
    const tagged = annotateAnalyticsLinks('<a href="./compare/argocd/">Compare</a><a href="./tools/">Tools</a>', '');
    assert.ok(tagged.includes('data-analytics-event="compare_open"'));
    assert.ok(tagged.includes('data-analytics-event="tool_open"'));
  } finally {
    rmSync(destination, { recursive: true, force: true });
  }
});
