#!/usr/bin/env python3
"""Capture a native PR review with a local-only GitHub fixture. Run from repo root:
python3 scripts/screenshots/pr_review.py /tmp/pr-review-shots [window-width]
"""
import json
import os
from pathlib import Path
import sys
import tempfile
import shutil
import subprocess
import time

A = 'internal/pipe/worker.go'
B = 'internal/pipe/worker_test.go'
BASE, PREVIOUS, HEAD = ('a' * 40, 'b' * 40, 'c' * 40)


def patch(path, lines):
    return f'diff --git a/{path} b/{path}\n--- a/{path}\n+++ b/{path}\n' + lines


worker = patch(A, '''@@ -18,4 +18,8 @@ func (w *Worker) Run(ctx context.Context) error {
-\tfor sample := range w.samples {
-\t\tw.record(sample)
+\tfor {
+\t\tselect {
+\t\tcase <-ctx.Done():
+\t\t\treturn ctx.Err()
+\t\tcase sample := <-w.samples:
+\t\t\tw.record(sample)
+\t\t}
 \t}
-\treturn nil
''')
test = patch(B, '''@@ -42,2 +42,5 @@ func TestWorkerStops(t *testing.T) {
 \tctx, cancel := context.WithCancel(context.Background())
 \tcancel()
+\tif err := worker.Run(ctx); err != context.Canceled {
+\t\tt.Fatalf("Run returned %v", err)
+\t}
''')


def fixture(args):
    def comment(login, body):
        return dict(author=dict(login=login), body=body, diffHunk='@@ -20 +20 @@\n- return nil\n+ return ctx.Err()')
    threads = [dict(id='active', path=A, line=22, diffSide='RIGHT', comments=dict(nodes=[comment('rhea-lane', 'What happens if the samples channel closes before cancellation?'), comment('mira-vale', 'Good catch. I’ll add a closed-channel case and a regression test.')])), dict(id='old', path=A, originalLine=20, isOutdated=True, isResolved=True, comments=dict(nodes=[comment('rhea-lane', 'Please return the cancellation reason to the caller.')]))]
    if args[:2] == ['pr', 'view']:
        return dict(number=42, url='https://github.com/example/pulse/pull/42', title='Stop pipeline workers on cancellation', author=dict(login='mira-vale'), baseRefName='main', headRefName='fix/worker-cancellation', state='OPEN', baseRefOid=BASE, headRefOid=HEAD)
    if 'user' in args: return 'rhea-lane'
    if '.status' in args: return 'ahead'
    if any('/reviews?' in a for a in args): return [[dict(user=dict(login='rhea-lane'), commit_id=PREVIOUS, submitted_at='2026-01-12T12:00:00Z')]]
    if 'graphql' in args and any(a.startswith('query=query') for a in args): return [dict(data=dict(repository=dict(pullRequest=dict(headRefOid=HEAD, reviewThreads=dict(nodes=threads)))))]
    if 'Accept: application/vnd.github.diff' in args: return worker + test
    raise SystemExit(1)


def wait_for_node(client, label):
    deadline = time.monotonic() + 12
    while time.monotonic() < deadline:
        nodes = client.rpc('tree')['nodes']
        matches = [node for node in nodes if node.get('label') == label]
        if len(matches) == 1:
            return matches[0]
        time.sleep(.15)
    raise RuntimeError(f'Expected one accessibility node named {label!r}')


def capture(out, width=1200):
    from shots import Automation, config_dir, git, palette, write_config
    out.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir='/tmp') as tmp:
        home = Path(tmp); root = str(home/'pulse'); os.mkdir(root); binary = home/'see'
        subprocess.run(['go','build','-tags','e2e','-o',str(binary),'.'], check=True)
        git(root, 'init', '-q', '-b', 'fix/worker-cancellation')
        for name, diff, line, prefix in (
            (A, worker, 18, 'package pipe\n\nimport "context"\n\ntype Worker struct { samples chan int; record func(int) }\n'),
            (B, test, 42, 'package pipe\n\nimport ("context"; "testing")\n')):
            path = Path(root) / name
            path.parent.mkdir(parents=True, exist_ok=True)
            hunk = diff.splitlines()[3:]
            declaration = hunk[0].split(' @@ ')[1]
            lines = [l[1:] for l in hunk[1:] if l.startswith((' ', '+'))]
            if name == B:
                declaration += '\n\tworker := &Worker{}'
            padding = line - 1 - len(prefix.splitlines()) - len(declaration.splitlines())
            path.write_text(prefix + '\n' * padding + declaration + '\n' + '\n'.join(lines) + '\n}\n')
        git(root, 'add', '.')
        git(root, '-c', 'commit.gpgsign=false', 'commit', '-qm', 'Stop pipeline workers on cancellation')
        write_config(tmp, root, dict(appearance='dark', session=dict(windowWidth=width,windowHeight=760)))
        cfg = Path(config_dir(tmp))/'config.json'
        cfg.write_text(json.dumps(dict(json.loads(cfg.read_text()), language='en')))
        shutil.copy2(__file__, home/'bin/gh')
        env = dict(os.environ, HOME=tmp, SHELL='/bin/zsh', PATH=f'{tmp}/bin:'+os.environ['PATH'], MYGO_AUTOMATION=tmp+'/sock')
        p = subprocess.Popen([binary,'--see-cli-open',root],env=env)
        try:
            c=Automation(tmp+'/sock'); deadline=time.monotonic()+20
            while not c.windows() and time.monotonic()<deadline: time.sleep(.2)
            c.idle()
            c.key('CmdOrCtrl+B')
            c.idle()
            palette(c, 'Git: Review Pull Request')
            discussion = wait_for_node(c, 'Discussion')
            c.idle()
            c.capture(str(out/'main.png'))
            c.rpc('act', {'id': discussion['id'], 'action': 'press'})
            wait_for_node(c, 'Resolve')
            c.idle()
            c.capture(str(out/'detail.png'))
        finally:
            p.terminate();p.wait()


if __name__ == '__main__':
    if Path(sys.argv[0]).name=='gh':
        result=fixture(sys.argv[1:]); print(result if isinstance(result,str) else json.dumps(result))
    else: capture(Path(sys.argv[1]), int(sys.argv[2]) if len(sys.argv) > 2 else 1200)
