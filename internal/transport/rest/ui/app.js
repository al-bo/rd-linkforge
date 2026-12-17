document.addEventListener('alpine:init', () => {
  Alpine.data('workspace', () => {
    // Keep credentials and network handles outside Alpine's reactive state.
    const key = 'linkforge.session'
    let session, socket, expiryTimer, reconnectTimer, noticeTimer, refreshTimer
    let attempts = 0
    let revision = 0
    let nextEvent = 0
    const dirty = new Set()
    const host = location.host + '/'
    const colors = ['violet', 'peach', 'blue', 'mint']
    const pages = new Map([['links','My links'], ['analytics','Analytics'], ['live','Live clicks']])
    const dates = new Intl.DateTimeFormat('en-US', {month:'short',day:'numeric',year:'numeric',timeZone:'UTC'})
    const times = new Intl.DateTimeFormat('en-GB', {hour:'2-digit',minute:'2-digit',second:'2-digit',timeZone:'UTC'})

    function remember(value) {
      try {
        if (value) sessionStorage.setItem(key, JSON.stringify(value))
        else sessionStorage.removeItem(key)
      } catch { /* Browsers with storage disabled can still sign in. */ }
    }

    return {
      signedIn: false, signUp: false, email: '', password: '', reveal: false,
      busy: false, menu: false, authError: '', page: 'links', notice: '',
      target: '', alias: '', expiry: '', editorError: '', created: '', copied: false, removing: '',
      query: '', status: '', prefix: host, limit: 12, now: Date.now(),
      links: [], loading: false, loadError: '', selected: '', days: 7, hover: null,
      ranges: [{days:1,label:'24 hours'}, {days:7,label:'7 days'}, {days:30,label:'30 days'}],
      chart: {bins:[], ticks:[], ranking:[], peak:1, total:0},
      feed: [], connection: 'offline',

      init() {
        let stored
        try { stored = JSON.parse(sessionStorage.getItem(key)) } catch { remember(null) }
        if (stored?.token && stored.expires > Date.now()) this.start(stored)
        else {
          remember(null)
          this.route()
        }
        setInterval(() => {
          if (!session) return
          if (Date.now() >= session.expires) return this.expire()
          this.now = Date.now()
          if (!this.activeLinks.some(l => l.code === this.selected)) this.selected = ''
        }, 15000)
      },

      route() {
        this.menu = false
        this.hover = null
        const hash = location.hash.slice(1)
        if (this.signedIn) {
          this.page = pages.has(hash) ? hash : 'links'
          if (this.page !== 'analytics') this.selected = ''
          document.title = this.pageTitle + ' · Linkforge'
          window.scrollTo(0,0)
        } else {
          this.signUp = hash === 'sign-up'
          this.authError = ''
          this.password = ''
          this.reveal = false
          document.title = (this.signUp ? 'Sign up' : 'Sign in') + ' · Linkforge'
        }
      },

      async request(path, {body, method, auth = true} = {}) {
        const current = session
        const headers = {Accept: 'application/json'}
        if (body) headers['Content-Type'] = 'application/json'
        if (auth) headers.Authorization = 'Bearer ' + current.token
        let response, data
        try {
          response = await fetch('/api/v1' + path, {
            method: method || (body ? 'POST' : 'GET'),
            body: body ? JSON.stringify(body) : undefined, headers,
            signal: AbortSignal.timeout(15000), cache: 'no-store', redirect: 'error',
          })
          if (response.status !== 204) data = await response.json()
        } catch {
          throw new Error('Cannot reach Linkforge. Check your connection and try again.')
        }
        if (response.ok) return data
        if (auth && response.status === 401 && session === current) this.expire()
        const messages = {
          email_taken: 'An account with this email already exists. Try signing in.',
          unauthorized: 'Incorrect email or password.',
          alias_taken: 'That alias is already taken. Choose another one.',
          forbidden: 'You don’t have access to this link.',
          expired: 'This link has expired.',
          not_found: 'This link no longer exists.',
        }
        const code = data?.error?.code
        let message = messages[code] || 'Something went wrong. Please try again.'
        if (code === 'validation_failed') {
          message = auth ? 'Check the URL, alias and expiration date.' : 'Check your email address and password.'
        }
        throw Object.assign(new Error(message), {code})
      },

      get authButton() {
        if (this.busy) return this.signUp ? 'Creating account…' : 'Signing in…'
        return this.signUp ? 'Create account' : 'Sign in'
      },

      async authenticate() {
        if (this.busy) return
        this.authError = ''
        this.email = this.email.trim()
        if (!this.email || !this.$refs.email.validity.valid) {
          this.authError = 'Enter a valid email address.'
          return
        }
        if (!this.password) {
          this.authError = 'Enter your password.'
          return
        }
        const size = new TextEncoder().encode(this.password).length
        if (this.signUp && (size < 8 || size > 72)) {
          this.authError = 'Password must be between 8 and 72 bytes.'
          return
        }
        const body = {email:this.email, password:this.password}
        this.busy = true
        let registered = false
        try {
          if (this.signUp) {
            await this.request('/auth/register', {body, auth:false})
            registered = true
          }
          const result = await this.request('/auth/login', {body, auth:false})
          this.start({email:body.email, token:result.access_token, expires:Date.now() + result.expires_in * 1000})
        } catch (error) {
          if (registered) {
            history.replaceState(null,'','#sign-in')
            this.route()
            this.authError = 'Account created. Sign in to continue.'
          } else this.authError = error.message
        } finally {
          this.busy = false
        }
      },

      start(value) {
        session = value
        remember(value)
        this.email = value.email
        this.password = ''
        this.reveal = false
        this.signedIn = true
        this.now = Date.now()
        expiryTimer = setTimeout(() => this.expire(), value.expires - this.now)
        if (!pages.has(location.hash.slice(1))) history.replaceState(null, '', '#links')
        this.route()
        this.loadLinks()
        this.connect()
      },

      expire() {
        this.logout()
        this.authError = 'Your session has expired. Please sign in again.'
      },

      logout() {
        remember(null)
        session = null
        revision++
        clearTimeout(expiryTimer)
        clearTimeout(reconnectTimer)
        clearTimeout(refreshTimer)
        refreshTimer = null
        dirty.clear()
        attempts = 0
        socket?.close()
        socket = null
        nextEvent = 0
        this.$refs.editor.close()
        this.$refs.remove.close()
        this.resetEditor()
        this.clearFilters()
        Object.assign(this, {
          signedIn:false, email:'', links:[], feed:[], received:0, notice:'', selected:'', days:7,
          loading:false, busy:false, loadError:'', connection:'offline', removing:'',
        })
        history.replaceState(null, '', '#sign-in')
        this.route()
      },

      get initial() { return this.email.slice(0,1).toUpperCase() },
      get pageTitle() { return pages.get(this.page) },
      get hasLinks() { return !this.loading && this.links.length > 0 },
      get showEmpty() { return !this.loading && !this.loadError && !this.links.length && this.page !== 'live' },
      get activeLinks() { return this.links.filter(link => !this.expired(link)) },
      get matches() {
        const needle = this.query.trim().toLowerCase()
        return this.links.filter(link => (!this.status || this.linkStatus(link) === this.status)
          && (this.shortName(link.code) + ' ' + link.target).toLowerCase().includes(needle))
      },
      get visibleLinks() { return this.matches.slice(0, this.limit) },
      get hasMore() { return this.matches.length > this.limit },
      showMore() { this.limit += 12 },
      clearFilters() { this.query = ''; this.status = ''; this.limit = 12 },
      expired(link) { return !!link.expires_at && Date.parse(link.expires_at) <= this.now },
      expires(link) { return link.expires_at ? 'Expires ' + new Date(link.expires_at).toLocaleString('en-US') : 'No expiration' },
      linkStatus(link) { return this.expired(link) ? 'Expired' : 'Active' },
      date(value) { return dates.format(new Date(value)) },
      shortName(code) { return host + code },
      shortURL(code) { return location.origin + '/' + encodeURIComponent(code) },
      tone(code) { return colors[(code.charCodeAt(0) + code.length) % colors.length] },
      number(n) { return Analytics.number.format(n) },

      async loadLinks() {
        if (!session) return
        const run = ++revision
        this.loading = true
        this.loadError = ''
        try {
          let cursor = ''
          const all = []
          do {
            const page = await this.request('/links?limit=100&cursor=' + encodeURIComponent(cursor))
            if (revision !== run) return
            all.push(...page.items)
            cursor = page.next_cursor
          } while (cursor)
          this.now = Date.now()
          this.links = all.reverse()
          if (!this.activeLinks.some(l => l.code === this.selected)) this.selected = ''
          this.loadStats(this.activeLinks)
        } catch (error) {
          if (run === revision) this.loadError = error.message
        } finally {
          if (run === revision) this.loading = false
        }
      },

      // The global top endpoint includes other accounts. Only query the owner's
      // active links, with a bounded number of in-flight requests.
      async loadStats(links) {
        const run = revision
        const from = new Date(Analytics.windowStart(Date.now(), 30)).toISOString()
        let index = 0
        const worker = async () => {
          while (run === revision && index < links.length) {
            const link = links[index++]
            const requestID = link.requestID = (link.requestID || 0) + 1
            try {
              const data = await this.request('/links/' + encodeURIComponent(link.code) + '/stats?from=' + from)
              if (run !== revision || link.requestID !== requestID) continue
              link.buckets = data.buckets.map(b => ({start:Date.parse(b.start), clicks:b.clicks}))
              link.failed = false
            } catch (error) {
              if (run !== revision || link.requestID !== requestID) continue
              if (error.code === 'expired') this.now = Date.now()
              link.failed = true
            }
          }
        }
        await Promise.all(Array.from({length: Math.min(links.length, 5)}, worker))
      },

      get statsReady() { return this.activeLinks.every(l => l.buckets && !l.failed) },
      get showStatsError() { return this.page !== 'live' && this.activeLinks.some(l => l.failed) },
      get weekTotal() {
        if (!this.statsReady) return '—'
        const start = Analytics.windowStart(this.now, 7)
        return this.number(this.activeLinks.reduce((sum, l) => sum + Analytics.count(l.buckets, start), 0))
      },
      weekClicks(link) {
        if (this.expired(link) || !link.buckets || link.failed) return '—'
        return this.number(Analytics.count(link.buckets, Analytics.windowStart(this.now, 7)))
      },
      countTitle(link) { return this.expired(link) ? 'Expired links have no analytics' : 'Clicks in the last 7 days' },
      inspect(code) {
        this.selected = code
        this.hover = null
        location.hash = 'analytics'
        window.scrollTo(0, 0)
      },
      updateChart() {
        if (this.signedIn && this.page === 'analytics' && this.statsReady) {
          this.chart = Analytics.chart(this.activeLinks, this.selected, this.days, this.now)
        } else {
          this.chart = {bins:[], ticks:[], ranking:[], peak:1, total:0}
        }
        this.hover = null
      },
      get chartLabel() { return this.statsReady ? this.number(this.chart.total) : '—' },
      get chartMessage() { return this.showStatsError ? 'Click data unavailable' : 'Loading click data…' },
      get rankingMessage() { return this.statsReady ? 'No clicks in this period yet.' : this.chartMessage },
      get tooltip() { return this.hover || (this.days === 1 ? 'Hourly · UTC' : 'Daily · UTC') },

      newLink() {
        this.resetEditor()
        this.$refs.editor.showModal()
        this.$nextTick(() => this.$refs.target.focus())
      },
      closeEditor() { this.$refs.editor.close() },
      guardDialog(event) { if (this.busy) event.preventDefault() },
      resetEditor() {
        Object.assign(this, {target:'', alias:'', expiry:'', created:'', editorError:'', copied:false})
      },
      async create() {
        if (this.busy) return
        this.editorError = ''
        const body = {target:this.target.trim(), alias:this.alias.trim()}
        if (!/^https?:\/\//i.test(body.target) || !URL.canParse(body.target)) {
          this.editorError = 'Enter a full URL starting with https:// or http://.'
          return
        }
        if (body.alias && (!/^[a-z0-9_-]{3,32}$/i.test(body.alias) || /^(api|ws|healthz|readyz|metrics|admin)$/i.test(body.alias))) {
          this.editorError = 'Choose a valid, non-reserved alias of 3–32 characters.'
          return
        }
        if (this.expiry) {
          const until = new Date(this.expiry)
          if (!(until.getTime() > Date.now())) {
            this.editorError = 'Choose an expiration in the future.'
            return
          }
          body.expires_at = until.toISOString()
        }
        const current = session
        this.busy = true
        try {
          const created = await this.request('/links', {method:'POST',body})
          if (current !== session) return
          this.created = created.code
          this.clearFilters()
          if (this.loading || this.loadError) this.loadLinks()
          else this.links.unshift({...created,buckets:[]})
          this.$nextTick(() => this.$refs.result.focus())
        } catch (error) {
          if (current === session) this.editorError = error.message
        } finally {
          if (current === session) this.busy = false
        }
      },
      askDelete(link) {
        this.removing = link.code
        this.editorError = ''
        this.$refs.remove.showModal()
      },
      cancelDelete() { this.$refs.remove.close() },
      async deleteLink() {
        const current = session
        const code = this.removing
        this.busy = true
        try {
          await this.request('/links/' + encodeURIComponent(code), {method:'DELETE'})
          if (current !== session) return
          this.links = this.links.filter(l => l.code !== code)
          this.feed = this.feed.filter(e => e.code !== code)
          this.cancelDelete()
          if (this.loading) this.loadLinks()
          this.toast('Link deleted')
        } catch (error) {
          if (current === session) this.editorError = error.message
        } finally {
          if (current === session) this.busy = false
        }
      },
      toast(text) {
        clearTimeout(noticeTimer)
        this.notice = text
        noticeTimer = setTimeout(() => { this.notice = '' }, 2500)
      },
      selectResult() { this.$refs.result.select() },
      async copy(code) {
        try {
          await navigator.clipboard.writeText(this.shortURL(code))
          if (this.created) this.copied = true
          else this.toast('Link copied')
        } catch {
          if (this.created) {
            this.selectResult()
            this.editorError = 'Copy the selected URL with Ctrl+C or ⌘C.'
          } else window.prompt('Copy your short link', this.shortURL(code))
        }
      },

      get connectionLabel() {
        return {online:'Connected', connecting:'Connecting…', offline:'Disconnected'}[this.connection]
      },
      get feedTitle() { return this.connection === 'online' ? 'Listening for clicks' : this.connectionLabel },
      get feedHint() {
        return this.connection === 'online' ? 'Open a short link in a new tab to see the click here.' : 'Your live feed will resume when the connection is restored.'
      },
      get sessionCount() {
        return this.number(this.received) + (this.received === 1 ? ' click' : ' clicks') + ' this session'
      },
      received: 0,
      destination(code) { return this.links.find(link => link.code === code)?.target || '' },
      eventTime(at) {
        const date = new Date(at)
        return Analytics.monthDay.format(date) + ' · ' + times.format(date)
      },

      connect() {
        if (!session) return
        clearTimeout(reconnectTimer)
        socket?.close()
        const scheme = location.protocol === 'https:' ? 'wss:' : 'ws:'
        const ws = socket = new WebSocket(scheme + '//' + location.host + '/ws/live')
        this.connection = 'connecting'
        ws.onopen = () => {
          if (socket === ws) ws.send(JSON.stringify({Authorization:'Bearer ' + session.token}))
        }
        ws.onmessage = ({data}) => {
          if (ws !== socket) return
          const event = JSON.parse(data)
          if (event.type === 'ready') {
            this.connection = 'online'
            if (attempts) this.loadLinks()
            attempts = 0
            return
          }
          if (this.connection !== 'online' || !event.code || !event.at) return
          this.feed = [{...event,id:++nextEvent}, ...this.feed.slice(0,99)]
          this.received++
          dirty.add(event.code)
          // Reconcile bursts with committed server counts. Avoid double-counting
          // events already included in a REST response.
          if (!refreshTimer) refreshTimer = setTimeout(() => {
            refreshTimer = null
            this.now = Date.now()
            const changed = this.activeLinks.filter(link => dirty.has(link.code))
            if (changed.length !== dirty.size) this.loadLinks()
            else this.loadStats(changed)
            dirty.clear()
          }, 400)
        }
        ws.onclose = event => {
          if (socket !== ws) return
          if (event.code === 1008 || session.expires <= Date.now()) return this.expire()
          this.connection = 'offline'
          const backoff = Math.min(30000, 1000 * 2 ** attempts++)
          reconnectTimer = setTimeout(() => this.connect(), backoff)
        }
      },
    }
  })
})
