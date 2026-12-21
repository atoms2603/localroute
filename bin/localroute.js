#!/usr/bin/env node

const { spawn } = require('child_process');
const path = require('path');

const binary = path.join(__dirname, 'account-router.exe');
const child = spawn(binary, process.argv.slice(2), {
  cwd: process.cwd(),
  stdio: 'inherit',
  windowsHide: false
});

child.on('error', (error) => {
  console.error(`localroute failed to start: ${error.message}`);
  process.exitCode = 1;
});

child.on('exit', (code, signal) => {
  if (signal) {
    process.kill(process.pid, signal);
  } else {
    process.exitCode = code === null ? 1 : code;
  }
});
