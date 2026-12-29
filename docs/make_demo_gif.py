#!/usr/bin/env python3
"""Render docs/demo.gif — a slow, captioned walkthrough of tofuflow run."""
from PIL import Image, ImageDraw, ImageFont

W, H = 1000, 620
BG = (22, 24, 31)
BAR = (16, 18, 24)
TEXT = (230, 233, 240)
MUTED = (154, 162, 180)
GREEN = (74, 222, 128)
BLUE = (96, 165, 250)
AMBER = (251, 191, 36)
RED = (248, 113, 113)
CYAN = (103, 232, 249)

MONO = "/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf"
MONO_B = "/usr/share/fonts/truetype/dejavu/DejaVuSansMono-Bold.ttf"
SANS = "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"
SANS_B = "/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf"


def font(path, size):
    return ImageFont.truetype(path, size)


def render(lines, caption, step):
    img = Image.new("RGB", (W, H), BG)
    d = ImageDraw.Draw(img)
    d.rectangle([0, 0, W, 42], fill=BAR)
    for i, c in enumerate([RED, AMBER, GREEN]):
        d.ellipse([16 + i * 24, 15, 28 + i * 24, 27], fill=c)
    d.text((W // 2 - 130, 13), "tofuflow — prod cluster", font=font(SANS, 14), fill=MUTED)
    d.text((W - 150, 13), step, font=font(SANS_B, 14), fill=CYAN)

    visible = lines[-20:]
    y = 62
    for text, color in visible:
        d.text((28, y), text, font=font(MONO_B if color in (GREEN, RED, AMBER) else MONO, 16), fill=color)
        y += 24

    d.rectangle([0, H - 64, W, H], fill=(14, 16, 22))
    d.rectangle([0, H - 64, 5, H], fill=BLUE)
    # simple wrap at ~88 chars
    words, rows, cur = caption.split(), [], ""
    for w in words:
        if len(cur) + len(w) + 1 > 88:
            rows.append(cur)
            cur = w
        else:
            cur = f"{cur} {w}".strip()
    rows.append(cur)
    y = H - 54 if len(rows) == 1 else H - 58
    for row in rows[:2]:
        d.text((24, y), row, font=font(SANS, 17), fill=TEXT)
        y += 24
    return img


frames, durations = [], []
lines = []


def add(caption, step, duration, new_lines=()):
    lines.extend(new_lines)
    frames.append(render(list(lines), caption, step))
    durations.append(duration)


def type_command(cmd, caption, step):
    prefix = "$ "
    for i in range(0, len(cmd) + 1, 2):
        frames.append(render(lines + [(prefix + cmd[:i] + "▌", TEXT)], caption, step))
        durations.append(110)
    lines.append((prefix + cmd, TEXT))
    frames.append(render(list(lines), caption, step))
    durations.append(900)


# Opening
add("fmt, init, validate and plan, with a structured impact summary.",
    "START", 2600)
type_command("tofuflow plan --env prod",
             "Production environment, explicit variable scope.",
             "STEP 0/5")

# Check phase
add("Formatting enforced before planning.", "STEP 1/5", 1400,
    [("", TEXT), ("[1/5] fmt check", BLUE)])
add("No formatting drift.", "STEP 1/5", 1600,
    [("  ok", GREEN)])
add("Backend and provider versions pinned by the lock file.", "STEP 2/5", 1400,
    [("[2/5] init", BLUE)])
add("Provider installation matches the lock file.", "STEP 2/5", 1800,
    [("  OpenTofu has been successfully initialized!", MUTED)])
add("Static validation before any provider calls.", "STEP 3/5", 1600,
    [("[3/5] validate", BLUE)])
add("Validation errors report file and line; planning does not proceed.", "STEP 3/5", 2000,
    [("  configuration valid", GREEN)])

# Plan phase
add("Plan written to a saved plan file for review and apply.", "STEP 4/5", 1600,
    [("[4/5] plan", BLUE)])
add("State refresh against live infrastructure.", "STEP 4/5", 1800,
    [("  google_sql_database_instance.main: Refreshing state...", MUTED),
     ("  google_container_cluster.prod: Refreshing state...", MUTED)])
add("Replacement detected on the production database instance.", "STEP 4/5", 2400,
    [("  # google_sql_database_instance.main must be replaced", RED),
     ("  -/+ resource \"google_sql_database_instance\" \"main\"", AMBER),
     ("        ~ settings.tier = \"db-custom-2\" -> \"db-custom-4\"", TEXT),
     ("  Plan: 1 to add, 2 to change, 1 to destroy.", TEXT)])

# Summary phase — the plain-English presentation
add("Structured summary generated from the saved plan.", "STEP 5/5", 1800,
    [("[5/5] summary", BLUE)])
add("Impact headline with unchanged resource count.", "STEP 5/5", 3000,
    [("", TEXT), ("Plan summary", CYAN),
     ("  1 replacement, 1 in-place update, 1 creation.", TEXT),
     ("  1 resource unchanged.", TEXT)])
add("Risk HIGH: stateful production resource replacement.", "STEP 5/5", 2800,
    [("", TEXT), ("  Risk: HIGH", RED),
     ("  create 1 · update 1 · replace 1 · delete 0 · unchanged 1", MUTED)])
add("Destroy and replace actions grouped first, with forcing attributes.", "STEP 5/5", 3200,
    [("", TEXT), ("Destroy / replace", RED),
     ("  [HIGH] google_sql_database_instance.main — replace", RED),
     ('      settings.tier: "db-custom-2" -> "db-custom-4"', AMBER),
     ("      reason: forced by attribute(s): settings.tier", AMBER),
     ("      reason: stateful resource; data loss and downtime risk", AMBER)])
add("In-place updates with attribute-level changes.", "STEP 5/5", 2800,
    [("", TEXT), ("Update in place", AMBER),
     ("  [MEDIUM] google_container_node_pool.workers — update", TEXT),
     ("      node_count: 3 -> 5", TEXT)])
add("Creations listed separately. Sensitive values masked in summaries.", "STEP 5/5", 2600,
    [("", TEXT), ("Create", GREEN),
     ("  [LOW] google_storage_bucket.logs — create", TEXT),
     ('      location: (none) -> "asia-south1"', TEXT)])
add("Scope ends at the plan. Apply uses the saved plan file directly.", "APPLY", 3000,
    [("", TEXT),
     ("Saved plan: .tofuflow/tfplan", CYAN),
     ("Apply with: tofu apply .tofuflow/tfplan", GREEN)])
add("Reviewed plan file is the apply input. No re-plan at apply time.", "DONE", 3400,
    [("", TEXT), ("✓  Impact grouped by action, risk-ranked", GREEN),
     ("✓  Attribute-level changes, sensitive values masked", GREEN),
     ("✓  Drift and unchanged resources reported", GREEN)])

frames[0].save("docs/demo.gif", save_all=True, append_images=frames[1:],
               duration=durations, loop=0, optimize=True)
print(f"wrote docs/demo.gif: {len(frames)} frames, {sum(durations)/1000:.1f}s loop")
