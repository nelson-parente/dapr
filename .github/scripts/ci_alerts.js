// Builds the CI alerts and posts them to a Discord webhook:
// - releaseFailure: one alert for each failed attempt of a release run.
// - scheduledReport: the scheduled workflows whose latest run is red.
//
// The webhook URL comes from DISCORD_WEBHOOK_URL. Without it, the alert goes to
// the job summary only.

const DISCORD_LIMIT = 2000
const DAY = 24 * 60 * 60 * 1000
// Longer than the interval of a monthly schedule.
const STOPPED_AFTER_DAYS = 45

const PUBLISH_JOBS = [
    ['GitHub release', /^Publish binaries/],
    ['Docker images', /^Publish docker images/],
    ['Helm chart', /^Publish helm charts/],
]

const isRed = (conclusion) =>
    !['success', 'skipped', 'neutral'].includes(conclusion)

const link = (text, url) => `[${text}](<${url}>)`

// Drops whole lines, so that a cut never breaks a link.
function fit(lines) {
    const kept = [...lines]
    let dropped = 0
    const text = () =>
        [...kept, ...(dropped ? [`… and ${dropped} more lines`] : [])].join(
            '\n'
        )
    while (text().length > DISCORD_LIMIT && kept.length > 1) {
        kept.pop()
        dropped++
    }
    return text()
}

async function post({ core, lines }) {
    await core.summary.addRaw(lines.join('\n\n'), true).write()

    const url = process.env.DISCORD_WEBHOOK_URL
    if (!url) {
        core.warning('DISCORD_WEBHOOK_URL is not set. No alert was sent.')
        return
    }
    const body = JSON.stringify({
        content: fit(lines),
        allowed_mentions: { parse: [] },
    })
    for (let attempt = 1; ; attempt++) {
        let error
        try {
            const res = await fetch(url, {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body,
            })
            if (res.ok) return
            error = `HTTP ${res.status}`
        } catch (e) {
            // The message of a fetch error can hold the URL, which is a secret.
            error = e.name
        }
        if (attempt === 3) throw new Error(`Discord post failed: ${error}`)
        await new Promise((resolve) => setTimeout(resolve, attempt * 5000))
    }
}

function releaseFailureLines(run, jobs) {
    const published = PUBLISH_JOBS.map(([label, pattern]) => {
        const matches = jobs.filter((j) => pattern.test(j.name))
        const ok = matches.filter((j) => j.conclusion === 'success').length
        const state = ok === 0 ? 'no' : ok === matches.length ? 'yes' : 'partly'
        return { label, state, found: matches.length > 0 }
    })
    const attempt = `attempt ${run.run_attempt}`
    const lines = []

    if (!published.some((p) => p.found)) {
        lines.push(`❌ **${run.name}** failed (${attempt})`)
    } else {
        lines.push(
            published.every((p) => p.state === 'yes')
                ? `⚠️ **Release ${run.head_branch}** is published, but its run failed (${attempt})`
                : `❌ **Release ${run.head_branch}** failed (${attempt})`,
            `Published: ${published
                .map((p) => `${p.label} ${p.state}`)
                .join(', ')}`
        )
    }
    lines.push(link('Workflow run', run.html_url))

    for (const j of jobs.filter((j) => isRed(j.conclusion))) {
        lines.push(`- ${j.conclusion}: ${link(j.name, j.html_url)}`)
    }
    return lines
}

async function releaseFailure({ github, context, core }) {
    const run = context.payload.workflow_run
    const jobs = await github.paginate(
        github.rest.actions.listJobsForWorkflowRunAttempt,
        {
            ...context.repo,
            run_id: run.id,
            attempt_number: run.run_attempt,
            per_page: 100,
        }
    )
    await post({ core, lines: releaseFailureLines(run, jobs) })
}

// The API keeps the runs of a workflow after its file or its schedule is deleted.
async function hasSchedule({ github, owner, repo, workflow }) {
    try {
        const { data } = await github.rest.repos.getContent({
            owner,
            repo,
            path: workflow.path,
        })
        return /^\s+schedule:/m.test(
            Buffer.from(data.content, 'base64').toString()
        )
    } catch (e) {
        if (e.status === 404) return false
        throw e
    }
}

// Returns the state of one workflow, or null if it has no schedule.
async function scheduledState({ github, owner, repo, workflow, branch, now }) {
    let runs = []
    // Filter here and not with the event, status and branch query parameters of
    // the API, which sometimes return runs that are weeks old.
    for (let page = 1; page <= 3; page++) {
        const { data } = await github.rest.actions.listWorkflowRuns({
            owner,
            repo,
            workflow_id: workflow.id,
            per_page: 100,
            page,
        })
        runs = runs.concat(
            data.workflow_runs.filter(
                (r) =>
                    r.event === 'schedule' &&
                    r.status === 'completed' &&
                    r.head_branch === branch
            )
        )
        if (runs.length > 0 || data.workflow_runs.length < 100) break
    }
    const file = { github, owner, repo, workflow }
    const name = `${repo}: ${workflow.name}`

    if (runs.length === 0) {
        // GitHub deletes old runs, so a workflow that it disabled long ago has none.
        if (workflow.state !== 'disabled_inactivity') return null
        if (!(await hasSchedule(file))) return null
        return { name, url: workflow.html_url, stopped: true }
    }

    const [latest] = runs
    const days = Math.floor((now - Date.parse(latest.created_at)) / DAY)
    const url = latest.html_url

    if (workflow.state !== 'active' || days > STOPPED_AFTER_DAYS) {
        // A maintainer who disables a workflow does so on purpose.
        if (workflow.state === 'disabled_manually') return null
        return (await hasSchedule(file))
            ? { name, url, stopped: true, days }
            : null
    }

    if (isRed(latest.conclusion) && !(await hasSchedule(file))) return null

    const green = runs.findIndex((r) => !isRed(r.conclusion))
    const streak = green === -1 ? runs.length : green
    return {
        name,
        url,
        streak,
        // The history can start before the oldest run on the page.
        atLeast: green === -1,
        since: streak > 0 ? runs[streak - 1].created_at.slice(0, 10) : null,
    }
}

function scheduledReportLines(states, errors) {
    const red = states
        .filter((s) => s.streak > 0)
        .sort((a, b) => a.since.localeCompare(b.since))
    const stopped = states.filter((s) => s.stopped)
    const problems = red.length + stopped.length

    const lines = [
        problems + errors.length === 0
            ? `✅ All ${states.length} scheduled workflows are green`
            : `❌ ${problems} of ${states.length} scheduled workflows need attention`,
    ]
    for (const s of red) {
        const more = s.atLeast ? 'at least ' : ''
        const runs = s.streak === 1 ? 'run' : 'runs'
        lines.push(
            `- ${link(s.name, s.url)}: last ${more}${s.streak} ${runs} red, since ${s.since}`
        )
    }
    for (const s of stopped) {
        lines.push(
            s.days === undefined
                ? `- ${link(s.name, s.url)}: disabled by GitHub, no scheduled run on record`
                : `- ${link(s.name, s.url)}: no scheduled run for ${s.days} days`
        )
    }
    for (const e of errors) lines.push(`- ${e}`)
    return lines
}

async function scheduledReport({ github, core, now = Date.now() }) {
    const states = []
    const errors = []
    const repos = process.env.REPOS.split(/\s+/).filter(Boolean)

    await Promise.all(
        repos.map(async (fullName) => {
            const [owner, repo] = fullName.split('/')
            try {
                const { data } = await github.rest.repos.get({ owner, repo })
                const workflows = await github.paginate(
                    github.rest.actions.listRepoWorkflows,
                    { owner, repo, per_page: 100 }
                )
                const files = workflows.filter((w) =>
                    w.path.startsWith('.github/')
                )
                // Small batches, to stay below the secondary rate limit.
                while (files.length > 0) {
                    const batch = files.splice(0, 5).map((workflow) =>
                        scheduledState({
                            github,
                            owner,
                            repo,
                            workflow,
                            branch: data.default_branch,
                            now,
                        })
                    )
                    states.push(...(await Promise.all(batch)).filter(Boolean))
                }
            } catch (e) {
                core.warning(`${fullName}: ${e.message}`)
                errors.push(`${fullName}: could not read its workflows`)
            }
        })
    )
    await post({ core, lines: scheduledReportLines(states, errors) })
}

module.exports = { releaseFailure, scheduledReport }
