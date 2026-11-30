import { describe, expect, it } from "vitest";
import { repositoryWorkspaceMetadata, repositoryWorkspaceProviders } from "./repository-workspace";

const metricsProvider = repositoryWorkspaceProviders.find((provider) => provider.capabilities.includes("metrics"))!;

describe("repository workspace metadata", () => {
  it("answers a label-values source for the Edge Watch cluster, so a sourced variable loads in a static export", async () => {
    const response = await repositoryWorkspaceMetadata(metricsProvider.id, { kind: "values", label: "cluster" }, undefined);
    expect(response.values).toEqual(["omega", "delta"]);
  });

  it("answers a label-values source that names a sample selector, so the Kubernetes explorer's variables load", async () => {
    const namespaces = await repositoryWorkspaceMetadata(metricsProvider.id, { kind: "values", label: "namespace", selector: "paprika_example_kubernetes_pod_ready" }, undefined);
    expect(namespaces.values).toEqual(["catalog", "checkout", "payments", "platform"]);
    const deployments = await repositoryWorkspaceMetadata(metricsProvider.id, { kind: "values", label: "deployment", selector: 'paprika_example_kubernetes_deployment_availability{namespace="payments"}' }, undefined);
    expect(deployments.values).toEqual(["fraud-worker", "ledger", "payments-api"]);
  });

  it("answers an unknown label with no values rather than failing", async () => {
    const response = await repositoryWorkspaceMetadata(metricsProvider.id, { kind: "values", label: "no_such_label" }, undefined);
    expect(response.values).toEqual([]);
  });
});
