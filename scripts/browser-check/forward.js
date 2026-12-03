// Serves each host port given as an argument on the container's own loopback,
// so pages load from http://127.0.0.1:PORT: a secure context, as on the host
// (clipboard, and so Share, and the service worker depend on it).
const net = require('node:net');

for (const port of process.argv.slice(2).map(Number)) {
  net.createServer(client => {
    const host = net.connect(port, 'host.docker.internal');
    client.pipe(host);
    host.pipe(client);
    host.on('error', () => client.destroy());
    client.on('error', () => host.destroy());
  }).listen(port, '127.0.0.1');
}
