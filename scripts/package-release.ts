import { cpSync, mkdirSync, mkdtempSync, rmSync, statSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'

function run(...command: string[]) {
  const result = Bun.spawnSync(command, { stdout: 'inherit', stderr: 'inherit' })
  if (!result.success) throw new Error('Failed to run ' + command[0])
}

if (process.arch !== 'arm64' && process.arch !== 'x64') throw new Error('Unsupported CPU for a Torro release.')
const arch = process.arch === 'arm64' ? 'arm64' : 'amd64'
const out = resolve('release')
mkdirSync(out, { recursive: true })

if (process.platform === 'darwin') {
  const app = 'dist/Torro.app'
  const engine = join(app, 'Contents/Helpers/torro-engine')
  const slice = arch === 'arm64' ? 'arm64' : 'x86_64'
  run('plutil', '-lint', join(app, 'Contents/Info.plist'))
  run('codesign', '--verify', '--deep', '--strict', app)
  for (const executable of [join(app, 'Contents/MacOS/torro'), join(app, 'Contents/MacOS/tjs'), engine]) {
    run('lipo', executable, '-verify_arch', slice)
  }
  run(engine, '--help')
  const archive = join(out, 'Torro-darwin-' + arch + '.zip')
  run('ditto', '-c', '-k', '--sequesterRsrc', '--keepParent', app, archive)
  run('unzip', '-tq', archive)
  console.log(archive)
} else if (process.platform === 'linux') {
  const engine = 'dist/executables/torro-engine'
  for (const executable of ['dist/torro', 'dist/launcher', engine]) {
    if (!(statSync(executable).mode & 0o111)) throw new Error('Missing executable bit on ' + executable)
  }
  run(engine, '--help')
  const scratch = mkdtempSync(join(tmpdir(), 'torro-release-'))
  const name = 'torro-linux-' + arch
  const archive = join(out, name + '.tar.gz')
  try {
    cpSync('dist', join(scratch, name), { recursive: true, verbatimSymlinks: true })
    cpSync('LICENSE', join(scratch, name, 'LICENSE'))
    run('tar', '-czf', archive, '-C', scratch, name)
    const result = Bun.spawnSync(['tar', '-tzf', archive], { stderr: 'inherit' })
    if (!result.success) throw new Error('Could not read the Linux archive.')
    console.log(archive)
  } finally {
    rmSync(scratch, { recursive: true, force: true })
  }
} else {
  throw new Error('Torro release packaging is supported on macOS and Linux.')
}
