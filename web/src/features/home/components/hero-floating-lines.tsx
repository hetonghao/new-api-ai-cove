/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { FloatingLines } from '@/components/backgrounds/floating-lines'

const HERO_ENABLED_WAVES: Array<'top' | 'middle' | 'bottom'> = ['middle']
const HERO_LINE_GRADIENT = ['#078fcc', '#38accd', '#e59e61', '#eb701b']

export function HeroFloatingLines() {
  return (
    <FloatingLines
      animationSpeed={0.55}
      className='home-hero-floating-field'
      enabledWaves={HERO_ENABLED_WAVES}
      interactive={false}
      lineCount={7}
      lineDistance={18}
      linesGradient={HERO_LINE_GRADIENT}
      mixBlendMode='normal'
      parallax={false}
    />
  )
}
