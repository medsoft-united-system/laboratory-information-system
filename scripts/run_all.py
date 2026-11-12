#!/usr/bin/env python3
"""Launch the configured HIS L10 and LIS without replacing keys or databases."""
import argparse
import os
from pathlib import Path
import re
import signal
import ssl
import subprocess
import time
import urllib.request

from integration_support import ROOT, NoRedirect, public_ca


def operator_plan(his_source, security_directory, integration_directory, network):
    his = Path(his_source).expanduser().resolve()
    security = Path(security_directory).expanduser().resolve()
    integration = Path(integration_directory).expanduser().resolve()
    if not (his / 'scripts/prepare-lab3-integration.py').is_file() or not (his / 'Makefile').is_file():
        raise ValueError('Set HIS_DIR to a HIS checkout with L10 (PR #23 or its merged version).')
    if not (his / '.env').is_file():
        raise ValueError('HIS is not configured. Follow its setup-development.py instructions; existing settings must be preserved.')
    if not (security / 'development-security.json').is_file():
        raise ValueError('Set HIS_SECURITY_DIR to the existing HIS security profile. This launcher does not recreate it.')
    if not (ROOT / '.env').is_file():
        raise ValueError('Create the LIS .env from .env.example and set a local database password first.')
    if not re.fullmatch(r'[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}', network):
        raise ValueError('Invalid LAB3_NETWORK name.')
    common = ['make', '-C', str(his)]
    parameters = ['SECURITY_DIR=' + str(security), 'INTEGRATION_SECURITY_DIR=' + str(integration),
                  'LAB3_NETWORK=' + network, 'TRUST_CA=0']
    return common + ['lab3-prepare'] + parameters, common + ['lab3-run'] + parameters, integration / 'lis-ca-cert.pem'


def compose_command():
    return ['docker', 'compose', '--project-directory', str(ROOT), '--env-file', str(ROOT / '.env'),
            '-f', str(ROOT / 'compose.yaml'), '-f', str(ROOT / 'compose.his.yaml')]


def wait_his(process, ca):
    context = ssl.create_default_context(cafile=str(public_ca(ca)))
    client = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect(),
                                       urllib.request.HTTPSHandler(context=context))
    deadline = time.monotonic() + 600
    while time.monotonic() < deadline:
        if process.poll() is not None:
            raise ValueError('HIS launcher exited before HTTPS readiness. See its startup output.')
        try:
            with client.open('https://localhost:5201/health/ready', timeout=3) as response:
                if response.status == 200:
                    return
        except OSError:
            pass
        time.sleep(0.5)
    raise ValueError('HIS did not become ready; check its configuration and free ports 5101/5201/5432.')


def stop_his(process):
    if process.poll() is not None:
        return
    if os.name == 'posix':
        os.killpg(process.pid, signal.SIGINT)
    else:
        process.send_signal(signal.CTRL_BREAK_EVENT)
    try:
        process.wait(timeout=20)
    except subprocess.TimeoutExpired:
        if os.name == 'posix':
            os.killpg(process.pid, signal.SIGKILL)
        else:
            process.kill()
        process.wait(timeout=5)


def run(args):
    prepare, launch, ca = operator_plan(args.his_source, args.security_directory, args.integration_directory, args.network)
    if args.check:
        print('Operator preflight passed; databases, keys and containers were not changed.')
        return 0
    subprocess.run(prepare, check=True)
    ca = public_ca(ca)
    environment = dict(os.environ, HIS_CA_FILE=str(ca), LAB3_NETWORK=args.network)
    process = subprocess.Popen(launch, start_new_session=os.name == 'posix')
    lis_attempted = False
    try:
        wait_his(process, ca)
        lis_attempted = True
        subprocess.run(compose_command() + ['up', '--build', '-d'], env=environment, check=True)
        print('HIS: https://localhost:5101 | LIS: http://127.0.0.1:8080', flush=True)
        print('In LIS configure https://his-api:5201 and enter the API key created in HIS. Stop: Ctrl+C.', flush=True)
        return process.wait()
    except KeyboardInterrupt:
        return 130
    finally:
        if lis_attempted:
            subprocess.run(compose_command() + ['stop', 'lis'], env=environment, check=False)
        stop_his(process)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--his-source', default=os.environ.get('HIS_DIR', str(ROOT.parent / 'hospital-information-system')))
    security = os.environ.get('HIS_SECURITY_DIR', str(Path.home() / '.local/share/MedSoft/development-security/408944'))
    parser.add_argument('--security-directory', default=security)
    parser.add_argument('--integration-directory', default=os.environ.get('HIS_INTEGRATION_SECURITY_DIR', security + '-lab3'))
    parser.add_argument('--network', default=os.environ.get('LAB3_NETWORK', 'medsoft-lab3'))
    parser.add_argument('--check', action='store_true', help='Check existing configuration paths without changing anything.')
    args = parser.parse_args()
    try:
        return run(args)
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        print(str(error) if isinstance(error, ValueError) else 'Launch failed; inspect the HIS/Docker startup output.')
        return 1


if __name__ == '__main__':
    raise SystemExit(main())
