#!/usr/bin/env python3
"""Disposable one-node Guitu test. Run on your Mac or Linux laptop. Keep open until Ctrl+C."""
import argparse
import hashlib
import http.client
import json
import os
from pathlib import Path
import platform
import re
import secrets
import select
import shlex
import signal
import socket
import subprocess
import sys
import tempfile
import time

HOST = '127.0.0.1'
PORTS = (8787, 28080)
FILES = ('guitu-api', 'guitu-proxy', 'rules.json')


def check_ports():
    for port in PORTS:
        with socket.socket() as sock:
            sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            try:
                sock.bind((HOST, port))
            except OSError as exc:
                raise SystemExit(f'Cannot bind {HOST}:{port}: {exc}') from exc


def verify():
    for port, path in zip(PORTS, ['/v1/status', '/']):
        client = http.client.HTTPConnection(HOST, port, timeout=4)
        try:
            client.request('GET', path)
            response = client.getresponse()
            data = response.read(1048576)
            if port == 8787:
                if response.status != 200 or not json.loads(data).get('services'):
                    raise ValueError('unexpected API status')
            elif response.status != 405 or b'only CONNECT is supported' not in data:
                raise ValueError('unexpected node response')
        finally:
            client.close()


def stop(proc):
    if proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(timeout=8)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()


def receive(directory, stream):
    for name in FILES:
        size, digest = stream.readline(100).split()
        size = int(size)
        if not 0 < size < 64 * 1024 * 1024:
            raise ValueError('invalid file size')
        data = stream.read(size)
        if len(data) != size or hashlib.sha256(data).hexdigest().encode() != digest:
            raise ValueError('incomplete or corrupt transfer: ' + name)
        target = directory / name
        target.write_bytes(data)
        target.chmod(0o600 if name == 'rules.json' else 0o700)


def remote():
    arch = {'x86_64': 'amd64', 'aarch64': 'arm64', 'arm64': 'arm64'}.get(platform.machine())
    if not arch or sys.platform != 'linux' or os.geteuid() == 0:
        sys.exit('Use a non-root account on AMD64 or ARM64 Linux')
    check_ports()
    os.umask(0o077)
    for sig in (signal.SIGHUP, signal.SIGINT, signal.SIGTERM, signal.SIGALRM):
        signal.signal(sig, lambda *_: sys.exit(1))
    signal.alarm(300)
    print(arch, flush=True)
    with tempfile.TemporaryDirectory(prefix='.guitu-test-', dir=Path.home()) as tmp:
        directory = Path(tmp)
        receive(directory, sys.stdin.buffer)
        signal.alarm(0)
        env = {'GUITU_SECRET': secrets.token_hex(32), 'GUITU_NODE_TOKEN': secrets.token_hex(32)}
        commands = [
            ['./guitu-api', '-listen', '127.0.0.1:8787', '-nodes', 'http://127.0.0.1:28080', '-probe-every', '0'],
            ['./guitu-proxy', '-listen', '127.0.0.1:28080', '-report-url', 'http://127.0.0.1:8787/v1/nodes/usage',
             '-report-every', '5s', '-drain-timeout', '2s'],
        ]
        children = []
        try:
            for command in commands:
                with (directory / (command[0] + '.log')).open('wb') as log:
                    children.append(subprocess.Popen(command, cwd=tmp, env=env, stdin=subprocess.DEVNULL,
                                                     stdout=log, stderr=log))
            for _ in range(80):
                time.sleep(0.125)
                if any(child.poll() is not None for child in children):
                    sys.exit('Startup failed; check Linux architecture, free ports and executable home directory')
                try:
                    verify()
                    break
                except (OSError, http.client.HTTPException):
                    continue
            else:
                sys.exit('Readiness timeout')
            print('READY ' + directory.name, flush=True)
            while True:
                if any(child.poll() is not None for child in children):
                    sys.exit('A test service stopped')
                if not select.select([sys.stdin], [], [], 45)[0]:
                    sys.exit('Client heartbeat expired')
                if not os.read(0, 1):
                    break
        finally:
            for child in reversed(children):
                stop(child)


def local():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('host', help='SSH alias or user@hostname')
    parser.add_argument('--check', action='store_true', help='start, verify both forwards and stop')
    args = parser.parse_args()
    if not re.fullmatch(r'(?:[A-Za-z0-9_][\w.-]*@)?[A-Za-z0-9][\w.-]*', args.host, re.ASCII):
        parser.error('use an SSH alias or user@hostname')
    check_ports()
    if getattr(__loader__, 'archive', None):
        import zipfile
        root = zipfile.Path(sys.argv[0]) / 'guitu-remote-test'
        script = root / 'scripts' / 'remote-test.py'
    else:
        script = Path(__file__).resolve()
        root = script.parents[1]
    ssh = ['ssh', '-T', '-o', 'ExitOnForwardFailure=yes', '-o', 'ConnectTimeout=12',
           '-o', 'ServerAliveInterval=10', '-o', 'ServerAliveCountMax=3', '-o', 'ForwardAgent=no',
           '-o', 'ControlMaster=no', '-o', 'ControlPath=none', '-o', 'StrictHostKeyChecking=yes']
    for port in PORTS:
        ssh.extend(['-L', f'{HOST}:{port}:{HOST}:{port}'])
    ssh.extend([args.host, 'python3 -I -c ' + shlex.quote(script.read_text()) + ' --worker'])
    # Ctrl+C belongs to the controller. Deliver EOF to the worker and wait for cleanup.
    ssh[1:1] = ['-o', 'BatchMode=yes']
    with subprocess.Popen(ssh, stdin=subprocess.PIPE, stdout=subprocess.PIPE, start_new_session=True) as session:
        assert session.stdout is not None and session.stdin is not None
        try:
            arch = session.stdout.readline(64).strip().decode()
            if arch not in ('amd64', 'arm64'):
                sys.exit('SSH preflight failed; check host key, account, Python 3 and login banners')
            print('Target: linux/' + arch, flush=True)
            for name in FILES:
                folder = root / 'rules' if name == 'rules.json' else root / 'build' / ('linux-' + arch)
                if not (folder / name).is_file():
                    sys.exit(f'Missing {name}; run mise exec -- make build GOARCH={arch} or use the test kit')
                data = (folder / name).read_bytes()
                session.stdin.write(f'{len(data)} {hashlib.sha256(data).hexdigest()}\n'.encode())
                session.stdin.write(data)
            session.stdin.flush()
            ready = session.stdout.readline(128).decode().strip()
            if not re.fullmatch(r'READY \.guitu-test-[a-z0-9_]+', ready):
                sys.exit('Remote startup failed')
            verify()
            print('API and node verified. http://127.0.0.1:8787/status', flush=True)
            if not args.check:
                print('Android preview: use USB forwarding. Chrome: unzip and load extension/dist. Test accounts only.')
                print('Read the test code privately in another terminal:')
                print(f'ssh {args.host} tail -n 1 {ready.split()[1]}/guitu-api.log')
                print('Keep this window open. Ctrl+C stops the session.', flush=True)
                while session.poll() is None:
                    session.stdin.write(b'.')
                    session.stdin.flush()
                    try:
                        session.wait(timeout=10)
                    except subprocess.TimeoutExpired:
                        pass
                sys.exit('SSH session ended unexpectedly')
        except KeyboardInterrupt:
            print('Stopping test session...')
        finally:
            try:
                session.stdin.close()
            except BrokenPipeError:
                pass
            try:
                session.wait(timeout=22)
            except subprocess.TimeoutExpired:
                stop(session)
        if session.returncode:
            sys.exit('SSH closed abnormally; verify cleanup on the test host')
        print('Test services stopped and temporary files removed.')


if __name__ == '__main__':
    try:
        if sys.argv[0] == '-c' and sys.argv[1:] == ['--worker']:
            remote()
        else:
            local()
    except (ValueError, OSError, http.client.HTTPException) as error:
        sys.exit(str(error))
