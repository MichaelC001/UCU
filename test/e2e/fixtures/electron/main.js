// Electron fixture: one window showing the shared web fixture, shown without activation.
// Arguments after the app path: --url=<url> --x=<x> --y=<y> (global top-left points).
const {app, BrowserWindow} = require('electron');

const arg = (name) => (process.argv.find((a) => a.startsWith(`--${name}=`)) || '').split('=').slice(1).join('=');

app.whenReady().then(() => {
  const w = new BrowserWindow({
    width: 600, height: 500, x: Number(arg('x')), y: Number(arg('y')),
    title: 'Eval Electron', show: false,
  });
  w.loadURL(arg('url'));
  w.showInactive();
});
