import { readFileSync } from "node:fs";
import * as path from "node:path";
import { describe, expect, it } from "vitest";
import { parse } from "yaml";

/**
 * Deploys migrate their database in an initContainer, as the database's owner
 * role, before the app starts. These pin what a copy-paste or a rename could
 * quietly break: the initContainer must run this build's own migrations (the
 * app's image), each environment must read its own owner credential, and the
 * app container must never be handed that credential.
 */

const K8S = path.join(process.cwd(), "k8s");
const ENVS = ["staging", "prod"] as const;
const RUNNER = ["node", "/app/migrate/index.js"];

type Doc = any;

const load = (...parts: string[]): Doc =>
  parse(readFileSync(path.join(K8S, ...parts), "utf8"));

const named = (list: Doc[] | undefined, name: string): Doc =>
  (list ?? []).find((item) => item.name === name);

const base = load("haruspex-base", "deployment.yaml");
const baseSpec = base.spec.template.spec;
const baseApp = named(baseSpec.containers, "haruspex");

describe("the base", () => {
  it("has no initContainer or owner volume of its own", () => {
    // bifrost renders previews from the base and adds its own `migrate`
    // initContainer, then strips the base's volumes; a mount left behind in
    // the base would point at a volume that no longer exists.
    expect(baseSpec.initContainers).toBeUndefined();
    expect(named(baseSpec.volumes, "migrate-secrets")).toBeUndefined();
  });
});

/** A Kubernetes memory quantity in Mi or Gi, as these manifests write them. */
const mebibytes = (quantity: string): number => {
  const match = /^(\d+)(Mi|Gi)$/.exec(quantity);
  if (!match) throw new Error(`unexpected memory quantity ${quantity}`);
  return Number(match[1]) * (match[2] === "Gi" ? 1024 : 1);
};

/**
 * A container's resources: a memory limit at least its request, and no CPU
 * limit (the fleet's convention: requests of a few millicores, never a
 * ceiling, so a burst is not throttled).
 */
const expectMemoryLimitOnly = (container: Doc) => {
  const { requests, limits } = container.resources;
  expect(Object.keys(limits)).toEqual(["memory"]);
  expect(mebibytes(limits.memory)).toBeGreaterThanOrEqual(
    mebibytes(requests.memory),
  );
};

describe("the base's pod hardening", () => {
  it("runs every container under the runtime's default seccomp profile", () => {
    // Pod-level, so it reaches the overlays' initContainer and the one
    // bifrost adds to previews, which has no securityContext of its own.
    expect(baseSpec.securityContext.seccompProfile).toEqual({
      type: "RuntimeDefault",
    });
  });

  it("gives the server a read-only root filesystem", () => {
    expect(baseApp.securityContext.readOnlyRootFilesystem).toBe(true);
  });

  it("limits the server's memory and not its CPU", () => {
    expectMemoryLimitOnly(baseApp);
  });

  it("drains before SIGTERM, inside the grace period", () => {
    // The native sleep action, not an exec of `sleep`: it needs nothing in
    // the image.
    const seconds = baseApp.lifecycle.preStop.sleep.seconds;
    expect(seconds).toBeGreaterThan(0);

    // The sleep, the server's own graceful shutdown, and the background work
    // it waits for after that (bounded at 10 s: ops.Service's after() and
    // auth's activeDayTimeout) run back to back and must all fit before the
    // kubelet's SIGKILL.
    const backgroundSeconds = 10;
    const main = readFileSync(
      path.join(process.cwd(), "api", "cmd", "haruspex", "main.go"),
      "utf8",
    );
    const shutdown = /shutdownTimeout\s*=\s*(\d+)\s*\*\s*time\.Second/.exec(
      main,
    );
    expect(shutdown, "shutdownTimeout in api/cmd/haruspex/main.go").not.toBe(
      null,
    );
    expect(
      seconds + Number(shutdown![1]) + backgroundSeconds,
    ).toBeLessThanOrEqual(baseSpec.terminationGracePeriodSeconds);
  });
});

describe.each(ENVS)("%s", (env) => {
  const secret = `haruspex-${env}-migrate-secrets`;
  const patch = load(`haruspex-${env}`, "deployment-patch.yaml");
  const patchSpec = patch.spec.template.spec;

  it("runs this build's runner, with the app's image", () => {
    expect(patchSpec.initContainers).toHaveLength(1);
    const migrate = named(patchSpec.initContainers, "migrate");
    // The same image name, so ArgoCD's kustomize image override replaces both.
    expect(migrate.image).toBe(baseApp.image);
    expect(migrate.command).toEqual(RUNNER);
    expect(migrate.securityContext).toEqual(baseApp.securityContext);
    expectMemoryLimitOnly(migrate);
    expect(named(migrate.volumeMounts, "migrate-secrets")).toEqual({
      name: "migrate-secrets",
      mountPath: "/mnt/migrate",
      readOnly: true,
    });
  });

  it("gives the initContainer its own environment's owner credential", () => {
    const migrate = named(patchSpec.initContainers, "migrate");
    expect(named(migrate.env, "DATABASE_URL")).toEqual({
      name: "DATABASE_URL",
      valueFrom: { secretKeyRef: { name: secret, key: "DATABASE_URL" } },
    });
    expect(named(patchSpec.volumes, "migrate-secrets").csi).toEqual({
      driver: "secrets-store.csi.k8s.io",
      readOnly: true,
      volumeAttributes: { secretProviderClass: secret },
    });

    const spc = load(`haruspex-${env}`, "secret-provider-class-migrate.yaml");
    expect(spc.metadata).toEqual({
      name: secret,
      namespace: `haruspex-${env}`,
    });
    expect(parse(spc.spec.parameters.secrets)).toEqual([
      {
        resourceName: `projects/ethans-services/secrets/haruspex_${env}_migrate_database_url/versions/latest`,
        path: "DATABASE_URL",
      },
    ]);
    expect(spc.spec.secretObjects).toEqual([
      {
        secretName: secret,
        type: "Opaque",
        data: [{ objectName: "DATABASE_URL", key: "DATABASE_URL" }],
      },
    ]);

    const kustomization = load(`haruspex-${env}`, "kustomization.yaml");
    expect(kustomization.resources).toContain(
      "secret-provider-class-migrate.yaml",
    );
  });

  it("never hands the owner credential to the app container", () => {
    for (const app of [baseApp, named(patchSpec.containers, "haruspex")]) {
      const text = JSON.stringify(app);
      expect(text).not.toContain("migrate-secrets");
      expect(text).not.toContain("migrate_database_url");
    }
    // The app's own SecretProviderClass is mounted at /mnt/secrets in the app
    // container, so the owner credential must not be one of its objects.
    const appSpc = readFileSync(
      path.join(K8S, `haruspex-${env}`, "secret-provider-class.yaml"),
      "utf8",
    );
    expect(appSpc).not.toContain("migrate_database_url");
  });
});
