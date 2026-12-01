/**
 * A short-lived replica that mounts one compiled MLLP source revision, for
 * E1-1's positive STATIC check (operator-bundle.spec.ts).
 *
 * The bundle API (:18081) must keep mounting no adapter (checks 8 and 9), so
 * the mount runs in its own `fi-fhir serve`, beside it, on the bundle stack's
 * database: the same binary, tenant, registry and database the fixture's side
 * processes use (e2e/fixture.sh `fixture_env`), plus the three MLLP variables
 * (FI_FHIR_MLLP_SOURCE_CONFIG_PATH, _DEFINITION_ID, _PRINCIPAL_ID). Like every
 * replica it writes its runtime-observation rows at startup, with replica id
 * `hostname-pid`, which is what a STATIC validation on the bundle API reads.
 * The listener checks the definition per message, so the replica starts while
 * that definition is still a draft.
 *
 * Inputs from run.sh: E2E_API_BIN, E2E_REGISTRY_PATH, E2E_RESULTS_DIR,
 * E2E_PG_HOST/PORT/USER/PASSWORD and E2E_BUNDLE_DATABASE. The log is
 * $E2E_RESULTS_DIR/logs/api-<name>.log, inside run.sh's panic scan.
 */
import { spawn, type ChildProcess } from 'node:child_process';
import { closeSync, openSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

const REQUIRED = [
  'E2E_API_BIN',
  'E2E_REGISTRY_PATH',
  'E2E_RESULTS_DIR',
  'E2E_PG_HOST',
  'E2E_PG_PORT',
  'E2E_PG_USER',
  'E2E_PG_PASSWORD',
  'E2E_BUNDLE_DATABASE'
] as const;

export interface MountReplicaOptions {
  /** Log and source-file stem: logs/api-<name>.log, logs/<name>-source.json. */
  name: string;
  /** The compiled source revision, byte for byte as the catalog stored it. */
  revisionJson: string;
  /** The lifecycle definition the listener would admit for. */
  definitionId: string;
  /** GraphQL/health port of the side process (the fixture uses 18095/18096). */
  port: number;
}

export interface MountReplica {
  /** The serve process's pid; its replica id ends in `-<pid>`. */
  pid: number;
  logPath: string;
  /** SIGTERM, then SIGKILL after 15 s; safe to call twice. */
  stop(): Promise<void>;
}

function tail(path: string, lines = 40): string {
  try {
    return readFileSync(path, 'utf8').split('\n').slice(-lines).join('\n');
  } catch {
    return '(no log)';
  }
}

function exited(child: ChildProcess): boolean {
  return child.exitCode !== null || child.signalCode !== null;
}

/** Starts the replica and resolves once its /health answers. */
export async function startMountReplica(options: MountReplicaOptions, budgetMs = 60_000): Promise<MountReplica> {
  const missing = REQUIRED.filter((name) => !process.env[name]);
  if (missing.length > 0) {
    throw new Error(`run.sh passes ${missing.join(', ')} for the mount replica; they are unset`);
  }
  const env = (name: (typeof REQUIRED)[number]) => process.env[name] as string;
  const logs = join(env('E2E_RESULTS_DIR'), 'logs');
  const sourcePath = join(logs, `${options.name}-source.json`);
  writeFileSync(sourcePath, options.revisionJson);
  const logPath = join(logs, `api-${options.name}.log`);
  const log = openSync(logPath, 'w');

  // Nothing FI_FHIR_* is inherited: the process gets exactly this.
  const childEnv: NodeJS.ProcessEnv = {
    PATH: process.env['PATH'] ?? '/usr/bin:/bin',
    HOME: process.env['HOME'] ?? '/tmp',
    TMPDIR: process.env['TMPDIR'] ?? '/tmp',
    FI_FHIR_DEPLOYMENT_TENANT_ID: 'tenant-a',
    FI_FHIR_INTEGRATION_REGISTRY_PATH: env('E2E_REGISTRY_PATH'),
    FI_FHIR_DATABASE_DRIVER: 'postgres',
    FI_FHIR_DATABASE_HOST: env('E2E_PG_HOST'),
    FI_FHIR_DATABASE_PORT: env('E2E_PG_PORT'),
    FI_FHIR_DATABASE_NAME: env('E2E_BUNDLE_DATABASE'),
    FI_FHIR_DATABASE_USERNAME: env('E2E_PG_USER'),
    FI_FHIR_DATABASE_PASSWORD: env('E2E_PG_PASSWORD'),
    FI_FHIR_DATABASE_SSL_MODE: 'disable',
    FI_FHIR_METRICS_ENABLED: 'false',
    // GraphQL is mandatory for serve; nothing calls it. Test strings, not credentials.
    FI_FHIR_GRAPHQL_ALLOWED_ORIGINS: 'http://127.0.0.1:1',
    FI_FHIR_GRAPHQL_PRINCIPAL_ID: 'e2e-mount',
    FI_FHIR_GRAPHQL_ROLES: 'integration:preview',
    FI_FHIR_GRAPHQL_BEARER_TOKEN: 'e2e-mount-graphql-not-a-secret-000',
    FI_FHIR_MLLP_SOURCE_CONFIG_PATH: sourcePath,
    FI_FHIR_MLLP_DEFINITION_ID: options.definitionId,
    FI_FHIR_MLLP_PRINCIPAL_ID: 'e2e-mllp-sender'
  };
  // Spawned directly (no shell), so child.pid is serve's own pid.
  const child = spawn(
    env('E2E_API_BIN'),
    ['serve', '--host', '127.0.0.1', '--port', String(options.port), '--no-playground', '--no-introspection'],
    { env: childEnv, stdio: ['ignore', log, log] }
  );
  closeSync(log);
  let spawnError: Error | null = null;
  const done = new Promise<void>((resolve) => {
    // A failed spawn emits 'error' and never 'exit'.
    child.once('error', (error) => {
      spawnError = error;
      resolve();
    });
    child.once('exit', () => resolve());
  });
  let stopped = false;
  const stop = async () => {
    if (stopped) return;
    stopped = true;
    if (child.pid === undefined || spawnError) return;
    if (!exited(child)) child.kill('SIGTERM');
    const killer = setTimeout(() => {
      if (!exited(child)) child.kill('SIGKILL');
    }, 15_000);
    await done;
    clearTimeout(killer);
  };

  if (child.pid === undefined) {
    await done;
    throw new Error(`could not spawn ${env('E2E_API_BIN')}: ${String(spawnError)}`);
  }
  const deadline = Date.now() + budgetMs;
  for (;;) {
    if (exited(child) || spawnError) {
      await stop();
      throw new Error(`the mount replica exited (${child.exitCode ?? child.signalCode}) before /health answered:\n${tail(logPath)}`);
    }
    try {
      const response = await fetch(`http://127.0.0.1:${options.port}/health`);
      if (response.ok) break;
    } catch {
      // not listening yet
    }
    if (Date.now() > deadline) {
      await stop();
      throw new Error(`the mount replica did not answer /health within ${budgetMs} ms:\n${tail(logPath)}`);
    }
    await new Promise((resolve) => setTimeout(resolve, 250));
  }
  return { pid: child.pid, logPath, stop };
}
