// A steady tick for the tab-title flash (app.js). Timers in a worker keep running at their
// rate while the tab is in the background, where the page's own timers are throttled.
let timer = 0;
self.onmessage = (e) => {
  clearInterval(timer);
  timer = e.data > 0 ? setInterval(() => self.postMessage(0), e.data) : 0;
};
