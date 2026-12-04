#!/usr/bin/env python3
"""Sample Kitten Meta TUI/daemon/tray resource usage from /proc.

mihomo is intentionally excluded. Example:
    ./scripts/resource-test.py --seconds 30
"""
import argparse
import os
import re
import time


def find_processes():
    roles = {}
    for pid in os.listdir("/proc"):
        if not pid.isdigit():
            continue
        try:
            args = open(f"/proc/{pid}/cmdline", "rb").read().replace(b"\0", b" ").decode("utf-8", "ignore")
        except OSError:
            continue
        if "kitten-meta-daemon" in args:
            roles.setdefault("daemon", int(pid))
        elif "kitten-meta-tray" in args:
            roles.setdefault("tray", int(pid))
        elif args.strip() == "kitten-meta" or args.strip().startswith("kitten-meta "):
            roles.setdefault("tui", int(pid))
    return roles


def sample(pid):
    try:
        stat = open(f"/proc/{pid}/stat").read().split()
        ticks = int(stat[13]) + int(stat[14])
        status = open(f"/proc/{pid}/status").read()
        rss = int(re.search(r"VmRSS:\s+(\d+)", status).group(1))
        threads = int(re.search(r"Threads:\s+(\d+)", status).group(1))
        pss = 0
        try:
            for line in open(f"/proc/{pid}/smaps_rollup"):
                if line.startswith("Pss:"):
                    pss = int(line.split()[1])
                    break
        except OSError:
            pass
        fds = len(os.listdir(f"/proc/{pid}/fd"))
        return {"ticks": ticks, "rss": rss, "pss": pss, "threads": threads, "fds": fds}
    except (OSError, AttributeError, ValueError):
        return None


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--seconds", type=int, default=30)
    ap.add_argument("--interval", type=float, default=1.0)
    args = ap.parse_args()

    roles = find_processes()
    if not roles:
        raise SystemExit("未找到 kitten-meta / kitten-meta-daemon / kitten-meta-tray 进程")
    clk = os.sysconf("SC_CLK_TCK")
    prev = {name: sample(pid) for name, pid in roles.items()}
    prev_t = time.time()
    cpu = {name: [] for name in roles}
    rows = {name: [] for name in roles}

    for _ in range(max(1, int(args.seconds / args.interval))):
        time.sleep(args.interval)
        now = time.time()
        dt = now - prev_t
        for name, pid in roles.items():
            cur = sample(pid)
            if not cur:
                continue
            before = prev.get(name)
            if before and dt > 0:
                cpu[name].append((cur["ticks"] - before["ticks"]) / clk / dt * 100.0)
            rows[name].append(cur)
            prev[name] = cur
        prev_t = now

    print("| 进程 | PID | RSS MB | PSS MB | CPU% 平均 | CPU% 峰值 | 线程 | FD |")
    print("| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
    total_rss = total_pss = total_cpu = 0.0
    total_threads = total_fds = 0
    for name in ("tui", "daemon", "tray"):
        if name not in roles:
            continue
        values = rows[name]
        if not values:
            continue
        last = values[-1]
        c = cpu[name]
        avg = sum(c) / len(c) if c else 0.0
        peak = max(c) if c else 0.0
        total_rss += last["rss"] / 1024.0
        total_pss += last["pss"] / 1024.0
        total_cpu += avg
        total_threads += last["threads"]
        total_fds += last["fds"]
        print(f"| {name} | {roles[name]} | {last['rss']/1024:.1f} | {last['pss']/1024:.1f} | {avg:.2f} | {peak:.2f} | {last['threads']} | {last['fds']} |")
    print(f"| **合计（不含 mihomo）** | | **{total_rss:.1f}** | **{total_pss:.1f}** | **{total_cpu:.2f}** | | **{total_threads}** | **{total_fds}** |")


if __name__ == "__main__":
    main()
