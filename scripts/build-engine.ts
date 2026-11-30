await Bun.build({
  entrypoints: ['src/engine/main.ts'],
  target: 'bun',
  compile: {
    outfile: 'executables/torro-engine',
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
