// Runs inside YouTube's page before its own code. YouTube tells its player
// which ads to show in a few fields of the video's JSON. Without those fields
// the player goes straight to the video.
(() => {
  const adFields = ['adPlacements', 'adSlots', 'playerAds', 'adBreakHeartbeatParams'];
  const isObject = v => v !== null && typeof v === 'object';

  function cleanPlayer(p) {
    if (isObject(p)) for (const f of adFields) if (f in p) delete p[f];
  }

  function clean(data) {
    if (!isObject(data)) return data;
    try {
      // The video's data comes alone, wrapped, or as one entry of a list.
      for (const d of Array.isArray(data) ? data : [data]) {
        if (!isObject(d)) continue;
        cleanPlayer(d);
        cleanPlayer(d.playerResponse);
        cleanPlayer(d.endpoint?.watchEndpoint?.unserializedPrefetchData?.playerResponse);
        // Ads between Shorts are entries of the queue.
        for (const holder of [d, d.reelWatchSequenceResponse]) {
          if (Array.isArray(holder?.entries)) {
            const keep = holder.entries.filter(e => !e?.command?.reelWatchEndpoint?.adClientParams?.isAd);
            if (keep.length !== holder.entries.length) holder.entries = keep;
          }
        }
      }
    } catch { /* never break the page over an ad */ }
    return data;
  }

  // A Proxy keeps the function's name, length and toString() as they were.
  const parse = JSON.parse;
  JSON.parse = new Proxy(parse, {apply: (f, self, args) => clean(Reflect.apply(f, self, args))});
  const json = Response.prototype.json;
  Response.prototype.json = new Proxy(json, {apply: (f, self, args) => Reflect.apply(f, self, args).then(clean)});
  const xhr = Object.getOwnPropertyDescriptor(XMLHttpRequest.prototype, 'response');
  Object.defineProperty(XMLHttpRequest.prototype, 'response', {
    ...xhr, get: new Proxy(xhr.get, {apply: (f, self, args) => {
      const v = Reflect.apply(f, self, args);
      return self.responseType === 'json' ? clean(v) : v;
    }}),
  });

  // The first video's data is written straight into the page.
  let initial;
  Object.defineProperty(window, 'ytInitialPlayerResponse', {
    configurable: true, enumerable: true, get: () => initial, set: v => { initial = clean(v) },
  });
})();
