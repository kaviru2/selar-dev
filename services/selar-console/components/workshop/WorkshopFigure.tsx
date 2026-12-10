// WorkshopFigure.tsx — the small drawings that accompany the "points" half
// of the Velora reading (ported from the workshop prototype). Colours are
// fixed on purpose: the figure is study material and must look the same in
// light and dark themes for every participant.

const INK = "#1d2340";

function Tanks() {
  return (
    <svg viewBox="0 0 300 225" role="img" aria-label="A chain of seven tanks stepping down a hill">
      <defs>
        <marker id="ws-arrow" markerWidth="6" markerHeight="6" refX="3" refY="3" orient="auto">
          <path d="M0 0 L6 3 L0 6Z" fill={INK} />
        </marker>
      </defs>
      <path d="M10 20 L290 210" stroke="#b9ab8c" strokeWidth="2" fill="none" />
      {[0, 1, 2, 3, 4, 5, 6].map((i) => {
        const x = 18 + i * 38;
        const y = 18 + i * 27;
        return (
          <g key={i}>
            <rect x={x} y={y} width="32" height="18" rx="4" fill="#7fb6e0" stroke={INK} strokeWidth="2" />
            <text x={x + 16} y={y + 13.5} fontSize="13" textAnchor="middle" fill={INK} fontWeight="700">{i + 1}</text>
            {i < 6 && <path d={`M${x + 32} ${y + 9} q7 2 7 16`} stroke={INK} strokeWidth="1.6" fill="none" markerEnd="url(#ws-arrow)" />}
            <circle cx={x + 3} cy={y - 7} r="6" fill="#2bb3a0" />
          </g>
        );
      })}
      <rect x="232" y="200" width="64" height="22" fill="#cde8a0" stroke={INK} strokeWidth="2" />
      <text x="264" y="216" fontSize="13" fontWeight="700" textAnchor="middle" fill={INK}>rice</text>
    </svg>
  );
}

function Calendar() {
  return (
    <svg viewBox="0 0 300 150" role="img" aria-label="A painted wooden turn-by-turn calendar">
      <rect x="8" y="8" width="284" height="134" rx="10" fill="#e6c79a" stroke={INK} strokeWidth="3" />
      {["A", "B", "C", "D", "E", "F"].map((f, i) => {
        const x = 22 + i * 45;
        return (
          <g key={f}>
            <rect x={x} y="30" width="36" height="36" rx="6" fill="#fffdf8" stroke={INK} strokeWidth="2" />
            <text x={x + 18} y="54" fontSize="18" textAnchor="middle" fontWeight="700" fill={INK}>{f}</text>
          </g>
        );
      })}
      <path d="M40 90 H260" stroke={INK} strokeWidth="2" strokeDasharray="6 5" />
      <path d="M252 84 l10 6 -10 6" fill={INK} />
      <text x="150" y="124" fontSize="17" textAnchor="middle" fill={INK} fontWeight="700">families take water in turn</text>
    </svg>
  );
}

export function WorkshopFigure({ name }: { name: string }) {
  const fig = name === "tanks" ? <Tanks /> : name === "calendar" ? <Calendar /> : null;
  return fig ? <figure className="ws-figure">{fig}</figure> : null;
}
