import { mkdirSync } from 'node:fs'

if (!Bun.semver.satisfies(Bun.version, '>=1.4.5')) {
  throw new Error('Bun 1.4.5 or newer is required to build the Torro engine.')
}

const localTestNetwork = process.argv.includes('--local-test-network')
const outfile = localTestNetwork ? 'build/torro-engine-test' : 'executables/torro-engine'
mkdirSync(localTestNetwork ? 'build' : 'executables', { recursive: true })

await Bun.build({
  define: { TORRO_LOCAL_TEST_NETWORK: String(localTestNetwork) },
  entrypoints: ['src/engine/main.ts'],
  target: 'bun',
  compile: {
    outfile,
    autoloadDotenv: false,
    autoloadBunfig: false,
  },
  plugins: [{
    name: 'tcp-peers',
    setup(build) {
      // These optional transports load native addons. uTP's libuv addon is incompatible with Bun.
      build.onResolve({ filter: /^(webrtc-polyfill|utp-native)$/ }, args => ({ path: args.path, namespace: 'disabled-transport' }))
      build.onLoad({ filter: /.*/, namespace: 'disabled-transport' }, ({ path }) => ({
        contents: path === 'utp-native' ? 'module.exports = {}'
          : 'export const RTCPeerConnection = undefined, RTCSessionDescription = undefined, RTCIceCandidate = undefined',
        loader: 'js',
      }))
    },
  }],
})
