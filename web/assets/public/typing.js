// Which way typing goes. Autocorrect on: inline, a native field on the terminal cursor whose
// edits (corrections included) are replayed as keys. Autocorrect off: raw, keys straight to
// the terminal. Pure, so it runs under Node; app.js asks here rather than testing the
// setting itself.

// Whether the setting is Auto (unset counts as Auto).
export const isAuto = (setting) => setting !== 'on' && setting !== 'off';

// The autocorrect setting resolved for this device and session. Auto is off with a physical
// keyboard. With an on-screen keyboard it follows the session: on while a coding agent has
// the terminal (`agent` true), off otherwise (false), and on when that is not known (null:
// no session).
export function autocorrectActive(setting, physicalKeyboard, agent = null) {
  if (!isAuto(setting)) return setting === 'on';
  return !physicalKeyboard && agent !== false;
}

// The input mode: 'inline' or 'raw'.
export function typingMode(setting, physicalKeyboard, agent = null) {
  return autocorrectActive(setting, physicalKeyboard, agent) ? 'inline' : 'raw';
}

// Programs an agent may start in the foreground of its terminal that want keys as typed: a
// shell, an editor (an agent's "open in editor"), a pager.
const NOT_PROSE = /^(sh|bash|zsh|fish|dash|ksh|mksh|tcsh|csh|nu|xonsh|vi|vim|nvim|view|nano|pico|emacs|micro|hx|helix|kak|ed|less|more|most|man|top|htop|btop|ssh|mosh|tmux|screen)$/;

// Whether a coding agent has the terminal of a session-list row: one was found in the pane's
// process tree (the host's detector, as for the sidebar's icons) and the foreground program is
// not a shell, editor or pager it started. null when there is no row.
export function agentInCharge(row) {
  if (!row) return null;
  if (!row.agent) return false;
  const cmd = String(row.command || '').replace(/^-/, '').replace(/^.*\//, '');
  return !NOT_PROSE.test(cmd);
}

// agentInCharge for the session on screen, steadied. An agent counts as soon as it is seen.
// It counts as gone at once when the foreground program changed with it (it exited to the
// shell, or opened an editor); with the same program still in front it is a detection that
// blipped (the host's process scan missed it), and it counts as gone only once it has been
// missing for `holdOff` ms. A different session takes its own state at once.
export class AgentFollower {
  constructor(holdOff = 3000) {
    this.holdOff = holdOff;
    this.key = undefined;
    this.state = null;
    this.command = undefined;
    this.goneAt = 0;
  }

  update(key, inCharge, now, command = '') {
    const moved = command !== this.command;
    this.command = command;
    if (key !== this.key) {
      Object.assign(this, { key, state: inCharge, goneAt: 0 });
    } else if (this.state === true && inCharge === false && !moved) {
      this.goneAt ||= now;
      if (now - this.goneAt >= this.holdOff) Object.assign(this, { state: false, goneAt: 0 });
    } else {
      Object.assign(this, { state: inCharge, goneAt: 0 });
    }
    return this.state;
  }
}

// Whether pasted text can go through the inline field, to be replayed like typing: one line
// with no control characters. A line break or a tab typed would be Enter or completion, so
// such text goes to the terminal as one paste (bracketed when the program asked for it).
export function pastesInline(text) {
  return !/[\x00-\x1f\x7f]/.test(text);
}
