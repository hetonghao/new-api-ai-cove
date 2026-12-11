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
import type { LogOtherData } from '../types'

export type ResponseModelObservation = NonNullable<
  LogOtherData['response_model']
>

function stripFreeSuffix(model: string): string {
  return model.endsWith('-free') ? model.slice(0, -'-free'.length) : model
}

/**
 * Compares two model names for display purposes, with the same equivalence
 * rule as the mismatch check: case, dot/hyphen and a trailing "-free" tier
 * suffix are all ignored. An empty name never matches.
 */
export function isSameResponseModelName(
  left: string | undefined,
  right: string | undefined
): boolean {
  const normalize = (value: string) =>
    stripFreeSuffix(value.toLowerCase().replaceAll('.', '-'))
  const a = normalize(left ?? '')
  const b = normalize(right ?? '')
  return a !== '' && a === b
}

/**
 * Decide whether an upstream response model deserves a mismatch warning.
 *
 * Mirrors relay/common/response_model.go: ignoring case and dot/hyphen differences,
 * the returned name is
 * compatible when it starts with the requested or upstream model (dated
 * versions, variants), including after a provider path such as
 * "deepseek/deepseek-v4.1-flash". A trailing deployment-tier suffix such as
 * "-free" is ignored on every side, so "muse-ember-1.1" and
 * "muse-ember-1.1-free" describe the same model. Nothing is stored; every row
 * is judged with the current rule.
 */
export function isResponseModelMismatch(
  observation: ResponseModelObservation | undefined
): boolean {
  if (!observation) return false
  const returned = stripFreeSuffix(
    (observation.returned_model ?? '').toLowerCase().replaceAll('.', '-')
  )
  if (returned.trim() === '') return false
  for (const candidate of [
    observation.requested_model,
    observation.upstream_model,
  ]) {
    const expected = stripFreeSuffix(
      (candidate ?? '').toLowerCase().replaceAll('.', '-')
    )
    if (expected === '') continue
    if (
      returned.startsWith(expected) ||
      returned.slice(returned.lastIndexOf('/') + 1).startsWith(expected)
    ) {
      return false
    }
  }
  return true
}
