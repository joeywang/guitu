"""Run with python3 scripts/test_remote.py after building the native Linux pair."""
import io
import runpy
import signal
import socket
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class Deployment(unittest.TestCase):
    def test_corrupt_payload(self):
        receive = runpy.run_path(str(ROOT / 'scripts/remote-test.py'))['receive']
        with tempfile.TemporaryDirectory() as tmp:
            with self.assertRaisesRegex(ValueError, 'corrupt transfer'):
                receive(Path(tmp), io.BytesIO(b'4 incorrect\ndata'))
            self.assertEqual(list(Path(tmp).iterdir()), [])

    def test_busy_port(self):
        with socket.socket() as taken:
            taken.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            taken.bind(('127.0.0.1', 28080))
            taken.listen()
            result = subprocess.run([sys.executable, 'scripts/remote-test.py', 'fixture', '--check'],
                                    cwd=ROOT, text=True, capture_output=True, timeout=5)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn('Cannot bind 127.0.0.1:28080', result.stderr)

    def test_session(self):
        with tempfile.TemporaryDirectory() as tmp:
            home = Path(tmp)
            # Execute the exact remote command locally. No network SSH connection.
            ssh = home / 'ssh'
            ssh.write_text('''#!/bin/bash
set -eu
[[ "$*" == *"ExitOnForwardFailure=yes"* && "$*" == *"127.0.0.1:8787:127.0.0.1:8787"* && "$*" == *"127.0.0.1:28080:127.0.0.1:28080"* ]]
exec bash -c "${!#}"
''')
            ssh.chmod(0o700)
            env = dict(os.environ, HOME=tmp, PATH=tmp + ':' + os.environ['PATH'])
            cmd = [sys.executable, os.environ.get('GUITU_TEST_ARCHIVE', 'scripts/remote-test.py')]
            for bad in ['-oProxyCommand=bad', 'host name']:
                self.assertEqual(subprocess.run(cmd + [bad], cwd=ROOT, env=env, stderr=subprocess.PIPE).returncode, 2)
            result = subprocess.run(cmd + ['fixture', '--check'], cwd=ROOT, env=env,
                                    text=True, capture_output=True, timeout=45)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn('API and node verified', result.stdout)
            self.assertEqual(list(home.glob('.guitu-test-*')), [])
            with subprocess.Popen(cmd + ['fixture'], cwd=ROOT, env=env, text=True,
                                  stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                  start_new_session=True) as live:
                assert live.stdout is not None
                self.assertIn('Target: linux/', live.stdout.readline())
                self.assertIn('API and node verified', live.stdout.readline())
                os.killpg(live.pid, signal.SIGINT)
                output, errors = live.communicate(timeout=30)
                self.assertEqual(live.returncode, 0, errors)
                self.assertIn('temporary files removed', output)
            self.assertEqual(list(home.glob('.guitu-test-*')), [])


if __name__ == '__main__':
    unittest.main()
