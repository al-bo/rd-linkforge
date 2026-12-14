// The API stores hourly buckets in UTC. Keep the same boundaries for every
// window, including the partial hour or day containing the current instant.
const Analytics = (() => {
  const hour = 3600000
  const day = 24 * hour
  const monthDay = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', timeZone: 'UTC' })
  const time = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', timeZone: 'UTC' })
  const number = new Intl.NumberFormat('en-US')

  function windowStart(now, days) {
    const unit = days === 1 ? hour : day
    return Math.floor(now / unit) * unit + unit - days * day
  }

  function count(buckets, from) {
    return buckets.reduce((sum, b) => sum + (b.start >= from ? b.clicks : 0), 0)
  }

  function chart(links, selected, days, now) {
    const start = windowStart(now, days)
    const hourly = days === 1
    const unit = hourly ? hour : day
    const bins = Array.from({length: hourly ? 24 : days}, (_, i) => ({
      start: start + i * unit, clicks: 0,
    }))
    const ranking = []
    for (const link of links) {
      if (!link.buckets) continue
      let total = 0
      for (const bucket of link.buckets) {
        const bin = bins[Math.floor((bucket.start - start) / unit)]
        if (!bin) continue
        total += bucket.clicks
        if (!selected || selected === link.code) bin.clicks += bucket.clicks
      }
      if (total) ranking.push({code: link.code, count: total})
    }
    ranking.sort((a, b) => b.count - a.count)

    const peak = Math.max(1, ...bins.map(b => b.clicks))
    const step = Math.ceil(peak / 4)
    const ticks = [4, 3, 2, 1, 0].map(v => v * step)
    bins.forEach((bin, index) => {
      const label = hourly ? time.format(bin.start) : monthDay.format(bin.start)
      const stride = hourly ? 6 : days === 7 ? 1 : 7
      bin.label = index % stride === 0 ? label : ''
      bin.tip = label + ' · ' + number.format(bin.clicks) + (bin.clicks === 1 ? ' click' : ' clicks')
      bin.height = 200 * bin.clicks / ticks[0]
    })
    return {
      bins, ticks, ranking: ranking.slice(0, 5),
      peak: ranking[0]?.count || 1,
      total: bins.reduce((n, b) => n + b.clicks, 0),
    }
  }
  return { windowStart, count, chart, number, monthDay }
})()
