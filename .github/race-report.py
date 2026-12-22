#!/usr/bin/env python3
"""Summarize retained go test -json events without changing the raw transcript."""
import argparse
import heapq
import json
import math
from pathlib import Path
import sys

DISPLAY_LIMIT = 20
NAME_LIMIT = 240
ACTIONS = {
    'start', 'run', 'pause', 'cont', 'pass', 'fail', 'skip', 'output', 'bench',
    'build-output', 'build-fail',
}


def display_name(value, field):
    result = {field: value[:NAME_LIMIT]}
    if len(value) > NAME_LIMIT:
        result[field + '_truncated'] = True
    return result


def displayed(package, test=None, **extra):
    result = display_name(package, 'package')
    if test is not None:
        result.update(display_name(test, 'test'))
    result.update(extra)
    return result


def summarize(source, go_exit):
    active = {}
    outcomes = {}
    packages = set()
    slow_roots = []
    slow_children = []
    problems = []
    problem_count = 0
    event_count = 0
    root_count = 0
    child_count = 0
    serial = 0

    def problem(line, reason):
        nonlocal problem_count
        problem_count += 1
        if len(problems) < DISPLAY_LIMIT:
            problems.append({'line': line, 'reason': reason})

    with source.open('rb') as stream:
        for number, raw in enumerate(stream, 1):
            event_count += 1
            try:
                event = json.loads(raw)
            except (ValueError, UnicodeDecodeError):
                problem(number, 'invalid JSON or UTF-8 event')
                continue
            if not isinstance(event, dict):
                problem(number, 'event is not an object')
                continue
            action = event.get('Action')
            if not isinstance(action, str) or action not in ACTIONS:
                problem(number, 'missing or unknown action')
                continue
            package = event.get('Package')
            if action.startswith('build-') and not package:
                package = event.get('ImportPath')
            if not isinstance(package, str) or not package:
                problem(number, 'missing or invalid package')
                continue
            test = event.get('Test')
            if test is not None and (not isinstance(test, str) or not test):
                problem(number, 'invalid test name')
                continue
            if action in ('run', 'pause', 'cont') and test is None:
                problem(number, 'test lifecycle event has no test')
                continue
            elapsed = event.get('Elapsed', 0)
            if isinstance(elapsed, bool) or not isinstance(elapsed, (int, float)) or not math.isfinite(elapsed) or elapsed < 0:
                problem(number, 'invalid elapsed duration')
                continue
            if 'Output' in event and not isinstance(event['Output'], str):
                problem(number, 'invalid output field')
                continue
            packages.add(package)
            key = (package, test)
            if action in ('run', 'pause', 'cont'):
                active[key] = action
            elif action in ('pass', 'fail', 'skip') and test is not None:
                active.pop(key, None)
                serial += 1
                record = displayed(package, test, action=action, elapsed_seconds=elapsed)
                if '/' in test:
                    child_count += 1
                    heap = slow_children
                else:
                    root_count += 1
                    heap = slow_roots
                item = (elapsed, serial, record)
                if len(heap) < DISPLAY_LIMIT:
                    heapq.heappush(heap, item)
                else:
                    heapq.heappushpop(heap, item)
            elif action in ('pass', 'fail', 'skip', 'build-fail') and test is None:
                outcomes[package] = {'package': package, 'action': action, 'elapsed_seconds': elapsed}
    if event_count == 0:
        problem(0, 'empty transcript')
    if not outcomes:
        problem(0, 'no final package outcome')
    unfinished_packages = packages.difference(outcomes)
    if unfinished_packages:
        problem(0, 'one or more packages have no final outcome')
    package_list = [displayed(name, action=outcomes[name]['action'], elapsed_seconds=outcomes[name]['elapsed_seconds']) for name in sorted(outcomes)[:DISPLAY_LIMIT]]
    active_list = [displayed(package, test, state=active[(package, test)]) for package, test in sorted(active)[:DISPLAY_LIMIT]]
    return {
        'schema_version': 1,
        'go_exit_code': go_exit,
        'event_count': event_count,
        'display_limit': DISPLAY_LIMIT,
        'package_outcomes_count': len(outcomes),
        'package_outcomes': package_list,
        'completed_top_level_count': root_count,
        'slow_top_level': [item[2] for item in sorted(slow_roots, reverse=True)],
        'completed_subtest_count': child_count,
        'slow_subtests': [item[2] for item in sorted(slow_children, reverse=True)],
        'active_test_count': len(active),
        'active_tests': active_list,
        'problem_count': problem_count,
        'problems': problems,
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('input', type=Path)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--go-exit', type=int, required=True)
    args = parser.parse_args()
    if not 0 <= args.go_exit <= 255:
        parser.error('--go-exit must be an exit status from0 through255')
    try:
        if args.input.resolve() == args.output.resolve():
            raise ValueError('summary output must differ from raw transcript')
        summary = summarize(args.input, args.go_exit)
        rendered = json.dumps(summary, indent=2, allow_nan=False) + '\n'
        args.output.write_text(rendered, encoding='utf-8')
    except (OSError, ValueError) as error:
        print('Race report failed: ' + str(error), file=sys.stderr)
        return 2
    # JSON is both the retained machine summary and the bounded human job log.
    # Root/subtest durations intentionally remain separate; no overlap sum.
    print(rendered, end='')
    return 1 if summary['problem_count'] else 0


if __name__ == '__main__':
    sys.exit(main())
