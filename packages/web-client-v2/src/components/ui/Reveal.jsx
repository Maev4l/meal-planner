import Icon from '../Icon';

// Password show/hide. Shared so the same control cannot be an eye icon on one
// screen and the words "show"/"hide" on another. The box stays 44px so the field row
// does not change; an invisible ::after carries the hit area to 48px (Android's 48dp
// minimum, which also clears iOS's 44pt) around an 18px glyph.
const Reveal = ({ shown, onToggle }) => (
  <button
    type="button"
    onClick={onToggle}
    aria-label={shown ? 'Hide password' : 'Show password'}
    aria-pressed={shown}
    className="relative flex-none grid place-items-center w-11 h-11 -mr-2 after:absolute after:content-[''] after:-inset-[2px] bg-transparent border-0 text-chalk-dim hover:text-chalk cursor-pointer transition active:duration-0 active:scale-90"
  >
    <Icon name={shown ? 'eye' : 'eye-off'} className="w-[18px] h-[18px]" />
  </button>
);

export default Reveal;
