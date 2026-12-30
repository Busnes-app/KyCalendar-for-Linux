// Dates and labels. Days travel as "2026-12-22"; times as RFC 3339 with an offset.
function pad(n) { return (n < 10 ? "0" : "") + n }
function day(s) { const p = s.split("-"); return new Date(+p[0], p[1] - 1, +p[2]) }
function ds(d) { return d.getFullYear() + "-" + pad(d.getMonth() + 1) + "-" + pad(d.getDate()) }
function add(d, n) { return new Date(d.getFullYear(), d.getMonth(), d.getDate() + n, d.getHours(), d.getMinutes()) }
// The end of what now starts at `to` and not at `from`. The clock on the wall counts, so days stay whole when
// it changes in between. Only where that would leave nothing, in an hour that comes twice, the length counts.
function moved(end, from, to) {
    const wall = d => Date.UTC(d.getFullYear(), d.getMonth(), d.getDate(), d.getHours(), d.getMinutes())
    const w = new Date(wall(end) + wall(to) - wall(from))
    const out = new Date(w.getUTCFullYear(), w.getUTCMonth(), w.getUTCDate(), w.getUTCHours(), w.getUTCMinutes())
    return out <= to && end > from ? new Date(to.getTime() + end.getTime() - from.getTime()) : out
}
function isDay(s) { return s.length === 10 }
function parse(s) { return isDay(s) ? day(s) : new Date(s) }
function iso(d) {
    const o = -d.getTimezoneOffset(), a = Math.abs(o)
    return ds(d) + "T" + pad(d.getHours()) + ":" + pad(d.getMinutes()) + ":00" + (o < 0 ? "-" : "+") + pad(Math.floor(a / 60)) + ":" + pad(a % 60)
}
function firstOfWeek(d, first) { return add(new Date(d.getFullYear(), d.getMonth(), d.getDate()), -((d.getDay() - first + 7) % 7)) }
function weekStart() { return Qt.locale().firstDayOfWeek % 7 }

function fmt(d, f) { return d.toLocaleDateString(Qt.locale(), f) }
function time(d) { return d.toLocaleTimeString(Qt.locale(), 1) }
function hour(h) {
    return Qt.locale().amText && Qt.locale().timeFormat(1).toLowerCase().indexOf("ap") >= 0
        ? new Date(2026, 0, 1, h).toLocaleTimeString(Qt.locale(), "h AP") : pad(h) + ":00"
}
function longDay(d) { return fmt(d, i18nc("a day with its weekday, Qt date format", "dddd, MMMM d")) }
function shortDay(d) { return fmt(d, i18nc("a short day with its weekday, Qt date format", "ddd, MMM d")) }
function fullDay(d) { return fmt(d, i18nc("a day with its year, Qt date format", "ddd, MMM d, yyyy")) }
function monthName(d) { return fmt(d, i18nc("a month with its year, Qt date format", "MMMM yyyy")) }

function sameDay(a, b) { return ds(a) === ds(b) }

// An event's time in words. An all-day end is the day after its last.
function when(e) {
    const s = parse(e.start), n = parse(e.end)
    if (e.all_day) {
        const last = add(n, -1)
        return sameDay(s, last) || last < s ? longDay(s) : i18nc("first day – last day", "%1 – %2", shortDay(s), shortDay(last))
    }
    if (sameDay(s, n))
        return i18nc("day, start – end", "%1, %2 – %3", longDay(s), time(s), time(n))
    return i18nc("start day, start – end day, end", "%1, %2 – %3, %4", shortDay(s), time(s), shortDay(n), time(n))
}
function rowTime(e) {
    if (e.all_day) return i18n("All day")
    return i18nc("start – end", "%1 – %2", time(new Date(e.start)), time(new Date(e.end)))
}
function due(s) {
    if (!s) return ""
    const d = parse(s), today = new Date()
    const name = sameDay(d, today) ? i18n("Today") : sameDay(d, add(today, 1)) ? i18n("Tomorrow") : sameDay(d, add(today, -1)) ? i18n("Yesterday") : shortDay(d)
    return isDay(s) ? name : i18nc("day, time", "%1, %2", name, time(d))
}

// An address as a person knows it.
function host(origin) { return (origin ?? "").replace("https://", "") }

// Fits a day's events into a column with room for `room` of them side by side. Where more overlap,
// the last place stands for the rest: { more: [events], start_min, end_min } opens the day.
function pack(events, room) {
    const out = [], rest = []
    for (const e of events) {
        if (e.lanes <= room) out.push({ event: e, start_min: e.start_min, end_min: e.end_min, lane: e.lane, lanes: e.lanes })
        else if (e.lane < room - 1) out.push({ event: e, start_min: e.start_min, end_min: e.end_min, lane: e.lane, lanes: room })
        else rest.push(e)
    }
    let group = null
    for (const e of rest) {
        const end = Math.max(e.end_min, e.start_min + 30)
        if (group && e.start_min < group.end_min) {
            group.more.push(e)
            group.end_min = Math.max(group.end_min, end)
        } else out.push(group = { more: [e], start_min: e.start_min, end_min: end, lane: room - 1, lanes: room })
    }
    return out.map(b => b.more && b.more.length === 1 ? { event: b.more[0], start_min: b.more[0].start_min, end_min: b.more[0].end_min, lane: b.lane, lanes: b.lanes } : b)
}

function weekdays() {
    const codes = ["SU", "MO", "TU", "WE", "TH", "FR", "SA"], first = weekStart(), out = []
    for (let i = 0; i < 7; i++) {
        const n = (first + i) % 7
        out.push({ code: codes[n], day: n, label: Qt.locale().standaloneDayName(n, 2), full: Qt.locale().standaloneDayName(n, 0) })
    }
    return out
}
function repeats() {
    return [{ value: "", label: i18n("Never") }, { value: "daily", label: i18n("Daily") }, { value: "weekly", label: i18n("Weekly") },
            { value: "monthly", label: i18n("Monthly") }, { value: "yearly", label: i18n("Yearly") }]
}
function sameRepeat(a, b) {
    return (a?.freq ?? "") === (b?.freq ?? "") && (a?.weekdays ?? []).join() === (b?.weekdays ?? []).join()
}
function repeatText(r) {
    if (!r || !r.freq) return ""
    if (r.freq === "custom") return i18n("Custom repeat")
    let text = repeats().find(x => x.value === r.freq)?.label ?? ""
    if (r.weekdays && r.weekdays.length)
        text = i18nc("Weekly on Mon, Wed", "%1 on %2", text, weekdays().filter(w => r.weekdays.includes(w.code)).map(w => Qt.locale().standaloneDayName(w.day, 1)).join(", "))
    return text
}
function answer(status) {
    switch (status) {
    case "ACCEPTED": return i18nc("answer to an invitation", "Yes")
    case "TENTATIVE": return i18nc("answer to an invitation", "Maybe")
    case "DECLINED": return i18nc("answer to an invitation", "No")
    }
    return i18nc("answer to an invitation", "Not answered")
}
function priorities() {
    return [{ value: 0, label: i18n("None") }, { value: 1, label: i18n("High") }, { value: 5, label: i18n("Medium") }, { value: 9, label: i18n("Low") }]
}
function priorityLevel(p) { return p === 0 ? 0 : p < 5 ? 1 : p === 5 ? 5 : 9 }

const palette = ["#3f6fb5", "#2f8f6b", "#b5622f", "#8a5bb0", "#b53f5f", "#2f8a9a", "#7a7a2f", "#6b7280"]
