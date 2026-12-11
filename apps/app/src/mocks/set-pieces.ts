import type { Schemas } from '@myfantasyprem/api-client';

import { PLAYERS, type PlayerRecord } from './world';

/**
 * Invented set-piece takers, deterministic: per club, the two best
 * forwards or midfielders take penalties, the two best midfielders or
 * defenders corners, and the best midfielder direct free kicks. Everyone
 * else is on no list (all null).
 */
type SetPieces = Schemas['PlayerSetPieces'];

const NONE: SetPieces = {
  penalties: null,
  cornersAndIndirectFreekicks: null,
  directFreekicks: null,
};

const ORDERS: ReadonlyMap<string, SetPieces> = (() => {
  const out = new Map<string, SetPieces>();
  const at = (p: PlayerRecord) => {
    let sp = out.get(p.id);
    if (!sp) out.set(p.id, (sp = { ...NONE }));
    return sp;
  };
  const byClub = new Map<string, PlayerRecord[]>();
  for (const p of PLAYERS) byClub.set(p.club.code, [...(byClub.get(p.club.code) ?? []), p]);
  for (const squad of byClub.values()) {
    const best = (...positions: string[]) =>
      squad.filter((p) => positions.includes(p.position)).sort((a, b) => b.quality - a.quality);
    best('FWD', 'MID')
      .slice(0, 2)
      .forEach((p, i) => (at(p).penalties = i + 1));
    best('MID', 'DEF')
      .slice(0, 2)
      .forEach((p, i) => (at(p).cornersAndIndirectFreekicks = i + 1));
    best('MID')
      .slice(0, 1)
      .forEach((p) => (at(p).directFreekicks = 1));
  }
  return out;
})();

export const setPiecesFor = (playerId: string): SetPieces => ORDERS.get(playerId) ?? NONE;
