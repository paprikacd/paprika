"""Provision the fixed Shorted dashboard reader using the operator's gcloud login."""
import argparse
import json
import subprocess
import urllib.error
import urllib.request
from usage import PROJECT, VIEW

SOURCE = "cloud_billing_export"
TABLE = "gcp_billing_export_v1_0131A8_05DE0E_271C10"
DATASET = "shorted_observe"
PRINCIPAL = (
    "principal://iam.googleapis.com/projects/334313144667/locations/global/workloadIdentityPools/"
    "vke-omega/subject/system:serviceaccount:shorted-jobs:shorted-cloud-usage"
)
BASE = f"https://bigquery.googleapis.com/bigquery/v2/projects/{PROJECT}/datasets"
VIEW_REF = {"projectId": PROJECT, "datasetId": DATASET, "tableId": "daily_net_cost"}
SQL = f"""SELECT DATE(usage_start_time, 'UTC') AS day, service.description AS service, currency,
 SUM(CAST(cost AS NUMERIC) + IFNULL((SELECT SUM(CAST(c.amount AS NUMERIC)) FROM UNNEST(credits) c),0)) AS net_cost,
 UNIX_SECONDS(MAX(usage_end_time)) AS last_usage
 FROM `{PROJECT}.{SOURCE}.{TABLE}`
 WHERE project.id='{PROJECT}' AND usage_start_time >= TIMESTAMP_SUB(CURRENT_TIMESTAMP(),INTERVAL 32 DAY)
 GROUP BY day,service,currency"""


def gcloud(*args):
    return subprocess.check_output(
        ["gcloud", *args, "--project=" + PROJECT, "--quiet"], text=True
    )


def setup():
    token = gcloud("auth", "print-access-token").strip()

    def api(path, method="GET", body=None, etag=None, optional=False):
        headers = {
            "Authorization": "Bearer " + token,
            "Content-Type": "application/json",
        }
        if etag:
            headers["If-Match"] = etag
        try:
            req = urllib.request.Request(
                BASE + path,
                method=method,
                headers=headers,
                data=json.dumps(body).encode() if body is not None else None,
            )
            with urllib.request.urlopen(req, timeout=30) as r:
                return json.load(r)
        except urllib.error.HTTPError as e:
            if optional and e.code == 404:
                return None
            raise

    source = api("/" + SOURCE)
    if source["location"] != "us-east1":
        raise ValueError("unexpected billing export location")
    if api("/" + DATASET, optional=True) is None:
        api(
            "",
            "POST",
            {
                "datasetReference": {"projectId": PROJECT, "datasetId": DATASET},
                "location": source["location"],
                "description": "Project-scoped aggregate usage for Shorted operations",
            },
        )
    table_path = f"/{DATASET}/tables/daily_net_cost"
    view = api(table_path, optional=True)
    if view is None:
        api(
            f"/{DATASET}/tables",
            "POST",
            {"tableReference": VIEW_REF, "view": {"query": SQL, "useLegacySql": False}},
        )
    elif view.get("view", {}).get("query") != SQL:
        raise ValueError("existing view SQL differs; review before updating")
    entry = {"view": VIEW_REF}
    if entry not in source["access"]:
        api(
            "/" + SOURCE,
            "PATCH",
            {"access": [*source["access"], entry]},
            source["etag"],
        )
    policy = api(table_path + ":getIamPolicy", "POST", {})
    binding = {"role": "roles/bigquery.dataViewer", "members": [PRINCIPAL]}
    if not any(
        b["role"] == binding["role"] and PRINCIPAL in b["members"]
        for b in policy.get("bindings", [])
    ):
        # Preserve the policy etag and any others granted table access.
        policy.setdefault("bindings", []).append(binding)
        api(table_path + ":setIamPolicy", "POST", {"policy": policy})
    edge_path = f"/{DATASET}/tables/edge_hourly"
    if api(edge_path, optional=True) is None:
        fields = [
            {"name": "window_end", "type": "TIMESTAMP", "mode": "REQUIRED"},
            {
                "name": "inserted_at",
                "type": "TIMESTAMP",
                "defaultValueExpression": "CURRENT_TIMESTAMP()",
            },
            {
                "name": "cache",
                "type": "RECORD",
                "mode": "REPEATED",
                "fields": [
                    {"name": "status", "type": "STRING", "mode": "REQUIRED"},
                    {"name": "requests", "type": "INTEGER", "mode": "REQUIRED"},
                    {"name": "bytes", "type": "INTEGER", "mode": "REQUIRED"},
                ],
            },
        ]
        api(
            f"/{DATASET}/tables",
            "POST",
            {
                "tableReference": {**VIEW_REF, "tableId": "edge_hourly"},
                "schema": {"fields": fields},
                "timePartitioning": {
                    "type": "DAY",
                    "field": "window_end",
                    "expirationMs": "259200000",
                },
                "requirePartitionFilter": True,
            },
        )
    edge = api(edge_path)
    fields = edge["schema"]["fields"]
    worker_field = {
        "name": "worker",
        "type": "RECORD",
        "mode": "NULLABLE",
        "fields": [
            {"name": name, "type": "INTEGER", "mode": "NULLABLE"}
            for name in ("requests", "errors")
        ],
    }
    existing = next((field for field in fields if field["name"] == "worker"), None)
    if existing is None:
        api(
            edge_path,
            "PATCH",
            {"schema": {"fields": [*fields, worker_field]}},
            edge["etag"],
        )
    elif existing != worker_field:
        raise ValueError("existing Worker aggregate schema differs")
    writer_role = "shortedEdgeAggregateWriter"
    roles = json.loads(gcloud("iam", "roles", "list", "--format=json"))

    def ensure_role(name, title, permissions):
        if not any(r["name"].endswith("/" + name) for r in roles):
            gcloud(
                "iam",
                "roles",
                "create",
                name,
                "--title=" + title,
                "--permissions=" + ",".join(permissions),
                "--stage=GA",
            )
        actual = json.loads(gcloud("iam", "roles", "describe", name, "--format=json"))[
            "includedPermissions"
        ]
        if name == writer_role and actual == ["bigquery.tables.updateData"]:
            gcloud(
                "iam", "roles", "update", name, "--add-permissions=bigquery.tables.get"
            )
        elif sorted(actual) != sorted(permissions):
            raise ValueError("role permissions differ: " + name)

    ensure_role(
        writer_role,
        "Shorted edge aggregate writer",
        ["bigquery.tables.get", "bigquery.tables.updateData"],
    )
    metadata_role = "shortedEdgeDatasetMetadata"
    ensure_role(metadata_role, "Shorted edge dataset lookup", ["bigquery.datasets.get"])
    publisher = (
        "principal://iam.googleapis.com/projects/334313144667/locations/global/workloadIdentityPools/"
        "github-pool/subject/repo:castlemilk/shorted.com.au:ref:refs/heads/main"
    )
    gcloud(
        "projects",
        "add-iam-policy-binding",
        PROJECT,
        "--role=projects/" + PROJECT + "/roles/" + metadata_role,
        "--member=" + publisher,
        "--condition=title=ShortedUsageDataset,expression=resource.name == 'projects/"
        + PROJECT
        + "/datasets/"
        + DATASET
        + "'",
        "--format=none",
    )
    policy = api(edge_path + ":getIamPolicy", "POST", {})
    changed = False
    for role, member in (
        ("roles/bigquery.dataViewer", PRINCIPAL),
        ("projects/" + PROJECT + "/roles/" + writer_role, publisher),
    ):
        if not any(
            b["role"] == role and member in b["members"]
            for b in policy.get("bindings", [])
        ):
            policy.setdefault("bindings", []).append(
                {"role": role, "members": [member]}
            )
            changed = True
    if changed:
        api(edge_path + ":setIamPolicy", "POST", {"policy": policy})
    role = "shortedCloudUsageReader"
    permissions = ["bigquery.jobs.create", "monitoring.timeSeries.list"]
    roles = json.loads(gcloud("iam", "roles", "list", "--format=json"))
    if not any(r["name"].endswith("/" + role) for r in roles):
        gcloud(
            "iam",
            "roles",
            "create",
            role,
            "--title=Shorted cloud usage reader",
            "--permissions=" + ",".join(permissions),
            "--stage=GA",
        )
    actual = json.loads(gcloud("iam", "roles", "describe", role, "--format=json"))
    if sorted(actual["includedPermissions"]) != sorted(permissions):
        raise ValueError("reader role permissions differ")
    gcloud(
        "projects",
        "add-iam-policy-binding",
        PROJECT,
        "--role=projects/" + PROJECT + "/roles/" + role,
        "--member=" + PRINCIPAL,
        "--condition=None",
        "--format=none",
    )
    print("Verified project-scoped view and workload identity permissions for", VIEW)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--apply", action="store_true", required=True)
    parser.parse_args()
    setup()
