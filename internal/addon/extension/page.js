// Safety net: if an ad still reaches the player, mute it and jump to its end.
(() => {
  let player, observer, timer, mutedByUs = false;

  function check() {
    clearTimeout(timer);
    const video = player.querySelector('video');
    if (!video) return;
    if (!player.classList.contains('ad-showing')) {
      if (mutedByUs) video.muted = mutedByUs = false;
      return;
    }
    if (!video.muted) video.muted = mutedByUs = true;
    if (Number.isFinite(video.duration) && video.duration > 0 && video.currentTime < video.duration - 0.2) {
      video.currentTime = video.duration;
    }
    player.querySelector('.ytp-ad-skip-button, .ytp-ad-skip-button-modern, .ytp-skip-ad-button')?.click();
    timer = setTimeout(check, 250);
  }

  function attach() {
    const found = document.querySelector('#movie_player, .html5-video-player');
    if (!found || found === player) return;
    player = found;
    observer?.disconnect();
    observer = new MutationObserver(check);
    observer.observe(player, {attributes: true, attributeFilter: ['class']});
    check();
  }

  setInterval(attach, 1000);
  document.addEventListener('DOMContentLoaded', attach);
})();
