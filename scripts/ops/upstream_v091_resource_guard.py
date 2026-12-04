"""Read-only host admission and a process-held lease for this task's workers."""
import datetime
import json
import os
from pathlib import Path
import subprocess

GIB = 1024**3
RUNTIME_ACTIONS = {"start", "start-engine"}
ACTIONS = RUNTIME_ACTIONS | {"stage", "artifacts"}


def _pressure(name):
    for line in Path("/proc/pressure/" + name).read_text().splitlines():
        if line.startswith("full "):
            return float(dict(field.split("=") for field in line.split()[1:])["avg10"])
    raise ValueError("missing full pressure for " + name)


def read_snapshot():
    """Never inspect container environments, application logs, or other projects."""
    memory = {}
    for line in Path("/proc/meminfo").read_text().splitlines():
        key, value = line.split(":", 1)
        if key in {"MemAvailable", "SwapTotal", "SwapFree"}:
            memory[key] = int(value.split()[0]) * 1024
    disk = os.statvfs("/mnt/sata0")
    result = {
        "observed_utc": datetime.datetime.now(datetime.timezone.utc).isoformat(),
        "available_memory": memory["MemAvailable"],
        "swap_total": memory["SwapTotal"], "swap_free": memory["SwapFree"],
        "available_disk": disk.f_bavail * disk.f_frsize,
        "cpu_count": os.cpu_count(), "load1": os.getloadavg()[0],
        "io_full_avg10": _pressure("io"), "memory_full_avg10": _pressure("memory"),
        "docker_available": False, "memory_limit": False, "swap_limit": False,
        "active_task_containers": None,
    }
    try:
        info = subprocess.run(
            ["docker", "info", "--format",
             '{"memory":{{json .MemoryLimit}},"swap":{{json .SwapLimit}}}'],
            capture_output=True, text=True, timeout=5, check=True,
        )
        capabilities = json.loads(info.stdout)
        running = subprocess.run(
            ["docker", "ps", "-q", "--filter", "label=knowhub.task=upstream-v091"],
            capture_output=True, text=True, timeout=5, check=True,
        )
        result.update(docker_available=True, memory_limit=capabilities["memory"],
                      swap_limit=capabilities["swap"],
                      active_task_containers=len(running.stdout.splitlines()))
    except (subprocess.SubprocessError, OSError, ValueError, KeyError):
        pass  # Unknown daemon state refuses runtime admission; never retry it.
    return result


def admission_reasons(snapshot, action, planned_disk_bytes=GIB, peak_memory_bytes=2 * GIB):
    if action not in ACTIONS or planned_disk_bytes < 0 or peak_memory_bytes < 0:
        raise ValueError("invalid resource admission request")
    reasons = []
    if snapshot["available_memory"] < max(8 * GIB, peak_memory_bytes + 4 * GIB):
        reasons.append("insufficient host MemAvailable for peak plus reserve")
    swap_total = snapshot["swap_total"]
    if swap_total and snapshot["swap_free"] < swap_total * 0.25:
        reasons.append("host swap is over 75 percent used")
    if snapshot["load1"] > snapshot["cpu_count"] * 0.75:
        reasons.append("host load exceeds 0.75 per CPU")
    if snapshot["available_disk"] < planned_disk_bytes + 8 * GIB:
        reasons.append("insufficient disk for planned peak plus 8 GiB reserve")
    if snapshot["io_full_avg10"] >= 10 or snapshot["memory_full_avg10"] >= 1:
        reasons.append("host IO or memory stall pressure is high")
    if action in RUNTIME_ACTIONS:
        if not snapshot["docker_available"] or not snapshot["memory_limit"]:
            reasons.append("Docker memory limits cannot be verified")
        if swap_total and not snapshot["swap_limit"]:
            reasons.append("kernel cannot enforce container swap limits")
        if snapshot["active_task_containers"] != 0:
            reasons.append("an earlier task container is active or its state is unknown")
    return reasons


def require_admission(action, planned_disk_bytes=GIB, peak_memory_bytes=2 * GIB):
    snapshot = read_snapshot()
    reasons = admission_reasons(snapshot, action, planned_disk_bytes, peak_memory_bytes)
    if reasons:
        raise RuntimeError("BLOCKED: test-host resource admission: " + "; ".join(reasons))
    return {"status": "ADMITTED", "action": action, "snapshot": snapshot,
            "planned_disk_bytes": planned_disk_bytes, "peak_memory_bytes": peak_memory_bytes}


def acquire_execution_lease(directory):
    """The worker holds this descriptor until exit, including after SSH disconnect."""
    import fcntl

    directory = Path(directory)
    if directory.resolve() != directory or directory.stat().st_uid != os.geteuid():
        raise RuntimeError("unsafe task lease directory")
    flags = os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW
    descriptor = os.open(directory / ".resource-execution.lock", flags, 0o600)
    lease = os.fdopen(descriptor, "r+")
    try:
        if os.fstat(descriptor).st_uid != os.geteuid():
            raise RuntimeError("task lease is not owned by this worker user")
        fcntl.flock(descriptor, fcntl.LOCK_EX | fcntl.LOCK_NB)
        lease.seek(0)
        lease.truncate()
        lease.write(json.dumps({"pid": os.getpid()}))
        lease.flush()
    except BaseException:
        lease.close()
        raise
    return lease
