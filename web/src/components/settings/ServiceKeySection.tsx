/**
 * <ServiceKeySection />
 *
 * Ajustes › Conexiones › Otra app: the key another app of the owner's reads their
 * totals with (ADR-0006, ADR-0009): spending per day and category, what they saved per
 * month, what is left free, the payments coming and their net worth, never a movement.
 *   no key     what it lets an app see, and [Crear clave]
 *   just made  "Copia esta clave ahora", the Clave with [Copiar], and [Listo]
 *   a key      "Clave ···x7Qa", when it was made and last used, and [Crear otra clave] /
 *              [Desactivar], each confirmed first
 *
 * The key is a secret shown once, kept as ShortcutKeyDialog keeps its own: only in this
 * component's state, so "Listo" or leaving Ajustes forgets it. One request about the
 * key at a time.
 */
import { KeyRoundIcon } from 'lucide-react'
import { useId, useState, type ReactNode } from 'react'
import { toast } from 'sonner'

import type { ServiceKey } from '@/api/types'
import { CopyField } from '@/components/CopyField'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import { formatDay, relativeTime } from '@/lib/format'
import { useCreateServiceKey, useRevokeServiceKey, useServiceKey } from '@/lib/queries'
import { ConfirmDialog, type ConfirmDone } from './ConfirmDialog'
import { focusWhenReady } from './focus'
import { problemMessage } from './problem'
import { SettingsRow } from './SettingsRow'

export function ServiceKeySection() {
  const current = useServiceKey()
  const create = useCreateServiceKey()
  const revoke = useRevokeServiceKey()
  const [secret, setSecret] = useState<string | null>(null)
  const [confirming, setConfirming] = useState<'replace' | 'revoke' | null>(null)
  const ids = useId()
  const headingId = `${ids}-titulo`
  const madeId = `${ids}-hecha`

  if (current.isPending) return null

  const busy = create.isPending || revoke.isPending
  const heading = () => document.getElementById(headingId)
  const madeLine = () => document.getElementById(madeId)

  const makeKey = (done?: ConfirmDone) => {
    if (busy) return
    create.mutate(undefined, {
      onSuccess: (made) => {
        setSecret(made.key)
        // Out of the mutation cache now: from here on the key lives only above.
        create.reset()
        if (done) done(madeLine)
        else focusWhenReady(madeLine)
      },
    })
  }

  const revokeKey = (done: ConfirmDone) => {
    if (busy) return
    revoke.mutate(undefined, {
      onSuccess: () => {
        toast('Desactivaste la clave.')
        done(heading)
      },
    })
  }

  let body: ReactNode
  if (secret !== null) {
    body = (
      <div className="flex flex-col gap-3">
        <p
          id={madeId}
          tabIndex={-1}
          className="text-body text-pretty text-foreground outline-none"
        >
          Copia esta clave ahora: no la volvemos a mostrar.
        </p>
        <CopyField label="Clave" copyLabel="Copiar clave" value={secret} />
        <Button
          variant="secondary"
          className="self-start"
          onClick={() => {
            setSecret(null)
            focusWhenReady(heading)
          }}
        >
          Listo
        </Button>
      </div>
    )
  } else if (current.isError) {
    body = (
      <p role="alert" className="text-body text-pretty text-muted-foreground">
        {problemMessage(current.error)}
      </p>
    )
  } else if (current.data.key) {
    body = (
      <SettingsRow
        className="pt-2"
        icon={KeyRoundIcon}
        title={`Clave ···${current.data.key.hint}`}
        headingLevel={4}
        description={howItIs(current.data.key)}
        actions={
          <>
            <Button
              variant="ghost"
              disabled={busy}
              onClick={() => setConfirming('replace')}
            >
              Crear otra clave
            </Button>
            <Button variant="plain" disabled={busy} onClick={() => setConfirming('revoke')}>
              Desactivar
            </Button>
          </>
        }
      />
    )
  } else {
    body = (
      <div className="flex flex-col gap-3">
        <p className="text-body text-pretty text-muted-foreground">
          Con una clave, otra app tuya puede leer cuánto gastas al día y por categoría,
          cuánto ahorras, cuánto te queda libre, qué pagos te faltan y tu patrimonio. No ve
          tus movimientos ni tus cuentas, y no puede cambiar nada.
        </p>
        {create.isError && (
          <p role="alert" className="text-small font-medium text-destructive">
            {problemMessage(create.error)}
          </p>
        )}
        <Button
          variant="secondary"
          className="self-start"
          aria-disabled={busy || undefined}
          onClick={() => makeKey()}
        >
          {create.isPending && <Spinner aria-hidden="true" />}
          Crear clave
        </Button>
      </div>
    )
  }

  return (
    <section aria-labelledby={headingId} className="flex flex-col gap-1 pt-4">
      <h3
        id={headingId}
        tabIndex={-1}
        className="text-body font-semibold text-foreground outline-none"
      >
        Otra app
      </h3>
      {body}
      <ConfirmDialog
        open={confirming === 'replace'}
        onOpenChange={(open) => {
          if (open) return
          setConfirming(null)
          create.reset()
        }}
        title="¿Crear otra clave?"
        description="La anterior deja de funcionar y tendrás que pegar la nueva en la otra app."
        action="Crear otra clave"
        pending={create.isPending}
        failure={create.error}
        onConfirm={makeKey}
      />
      <ConfirmDialog
        open={confirming === 'revoke'}
        onOpenChange={(open) => {
          if (open) return
          setConfirming(null)
          revoke.reset()
        }}
        title="¿Desactivar la clave?"
        description="La otra app deja de leer tus totales desde ahora."
        action="Desactivar clave"
        pending={revoke.isPending}
        failure={revoke.error}
        onConfirm={revokeKey}
      />
    </section>
  )
}

/** "Creada el 26 oct · Última vez hace 2 h", or that nobody used it yet. */
function howItIs(key: ServiceKey): string {
  const used = key.last_used_at
    ? `Última vez ${relativeTime(key.last_used_at)}`
    : 'Sin usar todavía'
  return `Creada el ${formatDay(key.created_at)} · ${used}`
}
