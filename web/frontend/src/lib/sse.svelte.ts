// Reactive Svelte 5 SSE store subscribing to GET /api/events.

class SSEStore {
  connected = $state(false);
  updateVersion = $state(0);
  lastEventType = $state('');

  private source: EventSource | null = null;
  private timer: ReturnType<typeof setTimeout> | null = null;

  connect(): void {
    if (this.source || typeof EventSource === 'undefined') return;
    const es = new EventSource('/api/events');
    es.addEventListener('ready', () => {
      this.connected = true;
    });
    es.addEventListener('update', (ev: MessageEvent) => {
      this.connected = true;
      try {
        const parsed = JSON.parse(ev.data) as { type?: string };
        this.lastEventType = parsed.type || 'update';
      } catch {
        this.lastEventType = 'update';
      }
      if (this.timer) clearTimeout(this.timer);
      this.timer = setTimeout(() => {
        this.timer = null;
        this.updateVersion += 1;
      }, 150);
    });
    es.onerror = () => {
      this.connected = false;
    };
    this.source = es;
  }

  disconnect(): void {
    if (this.timer) {
      clearTimeout(this.timer);
      this.timer = null;
    }
    if (this.source) {
      this.source.close();
      this.source = null;
    }
    this.connected = false;
  }
}

export const sseStore = new SSEStore();
