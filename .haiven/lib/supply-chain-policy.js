import fs from 'node:fs';
import path from 'node:path';
import { loadPolicy, policyAutomation } from '../policy/index.js';

const automation = policyAutomation(loadPolicy());
const clientPolicy = automation.clientArchitecture;
const clientCheckPolicy = automation.checks.clientArchitecture;
const supplyChainPolicy = automation.supplyChain;
export const HAIVEN_PNPM_VERSION = supplyChainPolicy.pnpmVersion;
export const HAIVEN_NODE_VERSION = supplyChainPolicy.nodeVersion;

const exists = (file) => fs.existsSync(file);
const read = (file) => fs.readFileSync(file, 'utf8');

function filesUnder(root, predicate) {
  if (!exists(root)) return [];
  const output = [];
  const visit = (current) => {
    for (const entry of fs.readdirSync(current, { withFileTypes: true })) {
      if (['.git', '.cache', 'node_modules', '.next', 'dist', 'build', 'coverage'].includes(entry.name)) continue;
      const absolute = path.join(current, entry.name);
      if (entry.isDirectory()) visit(absolute);
      else if (entry.isFile() && predicate(absolute)) output.push(absolute);
    }
  };
  visit(root);
  return output;
}

function requireSetting(text, key, expected, errors) {
  const escaped = String(expected).replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  if (!new RegExp(`^${key}:\\s*${escaped}\\s*$`, 'm').test(text)) {
    errors.push(`pnpm-workspace.yaml must set ${key}: ${expected}.`);
  }
}

function readJson(file) {
  try {
    return JSON.parse(read(file));
  } catch {
    return null;
  }
}

function hasDependency(pkg, name) {
  return Boolean(
    pkg?.dependencies?.[name] ||
    pkg?.devDependencies?.[name] ||
    pkg?.peerDependencies?.[name] ||
    pkg?.optionalDependencies?.[name]
  );
}

function validateClientArchitecture(repoRoot, errors, warnings) {
  const configPath = path.join(repoRoot, 'haiven.config.json');
  if (!exists(configPath)) return;
  const config = readJson(configPath);
  if (!config) {
    errors.push('haiven.config.json is not valid JSON.');
    return;
  }

  const client = config.clientArchitecture;
  if (!client) {
    errors.push(`${clientCheckPolicy.codes.missingArchitecture}: haiven.config.json must declare clientArchitecture. Run a current Haiven Compass init/sync or document an architecture exception.`);
    return;
  }

  const exception = client.exception;
  const hasException = Boolean(
    exception &&
    typeof exception === 'object' &&
    String(exception.reason || '').trim() &&
    String(exception.owner || '').trim() &&
    String(exception.reviewBy || '').trim()
  );
  const validStates = new Set(clientPolicy.validSurfaceStates);

  if (client.mode !== clientPolicy.defaultMode && !hasException) {
    errors.push(`${clientCheckPolicy.codes.invalidMode}: clientArchitecture.mode must be ${clientPolicy.defaultMode} unless a documented architecture exception exists.`);
  }

  for (const [surface, state] of Object.entries(client.surfaces || {})) {
    if (!validStates.has(state)) {
      errors.push(`${clientCheckPolicy.codes.invalidSurface}: surface '${surface}' has invalid state '${state}'. Use ${clientPolicy.validSurfaceStates.join(', ')}.`);
    }
  }

  const ios = client.surfaces?.ios;
  const android = client.surfaces?.android;
  const mobileActive = ios === 'active' || android === 'active';
  const mobilePlanned = mobileActive || ios === 'planned' || android === 'planned';
  const mobileRoot = exists(path.join(repoRoot, clientPolicy.mobileAppPath)) ? path.join(repoRoot, clientPolicy.mobileAppPath) : null;
  const mobilePkg = mobileRoot ? readJson(path.join(mobileRoot, 'package.json')) : null;

  if (mobilePlanned && client.mobileStack !== clientPolicy.defaultMobileStack && !hasException) {
    errors.push(`${clientCheckPolicy.codes.invalidMobileStack}: mobileStack must default to ${clientPolicy.defaultMobileStack} for planned or active mobile surfaces unless an exception is documented.`);
  }

  if (clientPolicy.disallowedMobileStrategies.includes(client.mobileStrategy) && !hasException) {
    errors.push(`${clientCheckPolicy.codes.webviewOnly}: ${client.mobileStrategy} is not an allowed default mobile architecture. Use ${clientPolicy.defaultMobileStrategy} or document an exception.`);
  }

  if (mobileActive && !mobileRoot) {
    errors.push(`${clientCheckPolicy.codes.missingMobileApp}: iOS or Android is active but ${clientPolicy.mobileAppPath} is missing. Active mobile surfaces require an Expo/React Native application.`);
  }

  if (mobileRoot && clientPolicy.requiredMobileDependencies.some(name => !hasDependency(mobilePkg, name))) {
    errors.push(`${clientCheckPolicy.codes.invalidMobileApp}: ${clientPolicy.mobileAppPath} exists but package.json does not declare ${clientPolicy.requiredMobileDependencies.join(' and ')}.`);
  }

  if (mobileRoot && hasDependency(mobilePkg, clientPolicy.webviewDependency) && client.mobileStrategy !== clientPolicy.defaultMobileStrategy && !hasException) {
    errors.push(`${clientCheckPolicy.codes.unboundedWebview}: ${clientPolicy.webviewDependency} is present without ${clientPolicy.defaultMobileStrategy} strategy. WebViews are an escape hatch, not the application architecture.`);
  }

  const webActive = client.surfaces?.web === 'active';
  const hasWeb = exists(path.join(repoRoot, 'apps', 'web')) || exists(path.join(repoRoot, 'apps', 'website')) || exists(path.join(repoRoot, 'app')) || exists(path.join(repoRoot, 'pages'));
  if (webActive && !hasWeb) {
    warnings.push(`${clientCheckPolicy.codes.missingWebApp}: web is declared active but no conventional web application path was detected.`);
  }

  const hasSharedClientCore = [
    ['packages', 'api-client'],
    ['packages', 'api'],
    ['packages', 'domain'],
    ['packages', 'contracts'],
    ['packages', 'schemas'],
    ['packages', 'auth']
  ].some(parts => exists(path.join(repoRoot, ...parts)));

  if (hasWeb && mobilePlanned && !hasSharedClientCore) {
    warnings.push(`${clientCheckPolicy.codes.missingSharedCore}: web plus planned mobile detected without an obvious shared client/domain package. Keep domain logic, contracts, auth, analytics semantics, and API access presentation-independent.`);
  }
}

export function validateSupplyChainPolicy(repoRoot) {
  const errors = [];
  const warnings = [];
  const packagePath = path.join(repoRoot, 'package.json');
  if (!exists(packagePath)) return { errors, warnings };

  let pkg;
  try {
    pkg = JSON.parse(read(packagePath));
  } catch {
    return { errors: ['package.json is not valid JSON.'], warnings };
  }

  if (pkg.packageManager !== `pnpm@${HAIVEN_PNPM_VERSION}`) errors.push(`package.json must pin packageManager to pnpm@${HAIVEN_PNPM_VERSION}.`);
  if (pkg.engines?.node !== `>=${HAIVEN_NODE_VERSION} <23`) errors.push(`package.json must constrain Node to >=${HAIVEN_NODE_VERSION} <23.`);
  const nodeVersionPath = path.join(repoRoot, '.node-version');
  if (!exists(nodeVersionPath) || read(nodeVersionPath).trim() !== HAIVEN_NODE_VERSION) errors.push(`.node-version must pin Node ${HAIVEN_NODE_VERSION}.`);
  if (!exists(path.join(repoRoot, 'pnpm-lock.yaml'))) errors.push('Missing committed pnpm-lock.yaml.');

  const workspacePath = path.join(repoRoot, 'pnpm-workspace.yaml');
  if (!exists(workspacePath)) {
    errors.push('Missing pnpm-workspace.yaml supply-chain policy.');
  } else {
    const workspace = read(workspacePath);
    requireSetting(workspace, 'minimumReleaseAge', supplyChainPolicy.minimumReleaseAge, errors);
    requireSetting(workspace, 'minimumReleaseAgeStrict', supplyChainPolicy.minimumReleaseAgeStrict, errors);
    requireSetting(workspace, 'minimumReleaseAgeIgnoreMissingTime', supplyChainPolicy.minimumReleaseAgeIgnoreMissingTime, errors);
    requireSetting(workspace, 'trustPolicy', supplyChainPolicy.trustPolicy, errors);
    requireSetting(workspace, 'trustLockfile', supplyChainPolicy.trustLockfile, errors);
    requireSetting(workspace, 'blockExoticSubdeps', supplyChainPolicy.blockExoticSubdeps, errors);
    requireSetting(workspace, 'strictDepBuilds', supplyChainPolicy.strictDepBuilds, errors);
    if (!/^allowBuilds:\s*(?:\{\})?\s*$/m.test(workspace)) errors.push('pnpm-workspace.yaml must define an explicit allowBuilds policy.');
  }

  const competingLocks = filesUnder(repoRoot, (file) => ['package-lock.json', 'npm-shrinkwrap.json', 'yarn.lock'].includes(path.basename(file)));
  for (const lock of competingLocks) errors.push(`Competing package-manager lockfile is prohibited: ${path.relative(repoRoot, lock).replaceAll('\\', '/')}`);

  const dockerfiles = filesUnder(repoRoot, (file) => /^Dockerfile(?:\..+)?$/i.test(path.basename(file)));
  for (const dockerfile of dockerfiles) {
    const relative = path.relative(repoRoot, dockerfile).replaceAll('\\', '/');
    const aliases = new Set();
    for (const base of read(dockerfile).matchAll(/^FROM\s+(?:--platform=\S+\s+)?(\S+)(?:\s+AS\s+(\S+))?/gmi)) {
      if (!aliases.has(base[1]) && !base[1].includes('@sha256:')) errors.push(`${relative} uses an unpinned container base: ${base[1]}`);
      if (base[2]) aliases.add(base[2]);
    }
  }

  const workflowRoot = path.join(repoRoot, '.github', 'workflows');
  const workflows = filesUnder(workflowRoot, (file) => /\.ya?ml$/i.test(file));
  if (!workflows.length) {
    errors.push('Missing GitHub Actions workflow security enforcement.');
  } else {
    const combined = workflows.map(read).join('\n');
    if (!/actions\/setup-node@/.test(combined)) errors.push('CI must install the pinned Node runtime with actions/setup-node.');
    for (const workflow of workflows) {
      const text = read(workflow);
      const relative = path.relative(repoRoot, workflow).replaceAll('\\', '/');
      if (!/^permissions:\s*\n(?:[ \t]+.*\n)*?[ \t]+contents:\s*read\s*$/m.test(text)) errors.push(`${relative} must declare top-level contents: read permissions.`);
      for (const match of text.matchAll(/^\s*-?\s*uses:\s*([^\s#]+).*$/gm)) {
        const target = match[1];
        if (target.startsWith('./') || target.startsWith('docker://')) continue;
        if (!/^[0-9a-f]{40}$/i.test(target.split('@').at(-1))) errors.push(`${relative} uses mutable action reference: ${target}`);
      }
      const checkoutCount = (text.match(/uses:\s*actions\/checkout@/g) || []).length;
      const credentialFreeCount = (text.match(/persist-credentials:\s*false/g) || []).length;
      if (credentialFreeCount < checkoutCount) errors.push(`${relative} must disable persisted credentials for every checkout.`);
      if (/\bpull_request_target\s*:/.test(text)) errors.push(`${relative} may not use pull_request_target.`);
      if (/runs-on:\s*(?:\[[^\]]*self-hosted|self-hosted)/i.test(text)) errors.push(`${relative} may not run CI on self-hosted runners.`);
      if (/\b(?:NPM_TOKEN|NODE_AUTH_TOKEN)\b/.test(text)) errors.push(`${relative} contains a reusable npm publication token.`);
      for (const install of text.matchAll(/run:\s*pnpm\s+install([^\n]*)/g)) if (!install[1].includes('--frozen-lockfile')) errors.push(`${relative} has a non-frozen pnpm install.`);
      for (const version of text.matchAll(/node-version:\s*['"]?([^\s'"#]+)['"]?/g)) if (version[1] !== HAIVEN_NODE_VERSION) errors.push(`${relative} must pin setup-node to ${HAIVEN_NODE_VERSION}.`);
    }
    if (!/pnpm\s+(?:run\s+)?audit[^\n]*--audit-level=(?:high|critical)/.test(combined)) errors.push('CI must audit the complete pnpm dependency graph at high severity or stricter.');
    if (!/actions\/dependency-review-action@/.test(combined)) errors.push('CI must perform dependency review.');
    if (!/github\/codeql-action\/(?:init|analyze)@/.test(combined)) errors.push('CI must run CodeQL or an approved equivalent.');
    if (!/(?:anchore\/sbom-action@|cyclonedx)/i.test(combined)) errors.push('CI must generate a CycloneDX-compatible SBOM.');
  }

  const dependabotPath = path.join(repoRoot, '.github', 'dependabot.yml');
  if (!exists(dependabotPath)) {
    errors.push('Missing .github/dependabot.yml.');
  } else {
    const dependabot = read(dependabotPath);
    if (!/package-ecosystem:\s*["']?npm["']?/.test(dependabot)) errors.push('Dependabot must monitor npm dependencies.');
    if (!/package-ecosystem:\s*["']?github-actions["']?/.test(dependabot)) errors.push('Dependabot must monitor GitHub Actions.');
  }

  validateClientArchitecture(repoRoot, errors, warnings);
  return { errors, warnings };
}
