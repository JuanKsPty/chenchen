# ADR 0006 — Un resumen para otra app de la persona, con su propia clave

- **Estado:** aceptada; el ADR 0009 le agrega el plan, los pagos y las categorías
- **Fecha:** 2026-12-27

## Contexto

Otra app de la persona, en el mismo servidor, quiere mostrar su gasto por día, su ahorro
del mes y su patrimonio al lado de otras cosas. No necesita movimientos, comercios ni
cuentas, y lee una vez al día, sin nadie delante.

Las credenciales que ya hay dan de más o no sirven: una sesión lo puede todo, el acceso de
Claude (ADR 0004) lee movimientos y puede escribir, y la clave de un Atajo solo anota.

## Decisión

`GET /api/service/summary?from=AAAA-MM-DD&to=AAAA-MM-DD`, con los dos días incluidos, en
hora de Panamá y hasta 366 días:

```json
{
  "days": [{ "day": "2027-01-03", "spend": 12.50, "paid_by_other": 4.00 }],
  "months": [{ "month": "2027-01", "saved": 100.00, "planned": 150.00 }],
  "net_worth": { "as_of": "2027-01-03", "value": 1000.00 }
}
```

`days` y `months` siempre son arreglos. Los montos son números en dólares, escritos desde
los centavos sin pasar por un `float`.

### Las cifras son las de la app

- **`days[].spend`** es el gasto de Gastos: gasto, comisiones e intereses menos
  reembolsos, sin transferencias. Un día con más reembolsos que gastos es negativo.
- **`days[].paid_by_other`** es la parte de `spend` en tarjetas que paga otra persona
  (ADR 0007).
- **Las compras anotadas pendientes cuentan,** igual que en Gastos (ADR 0002). Cuando llega
  su línea, cuenta la línea en el día que imprimió el banco, así que un día ya leído puede
  cambiar: quien lee vuelve a pedir los días recientes.
- **Un día que ningún estado cubre no se manda,** aunque tenga compras anotadas: no es un
  cero, es que aún no se sabe. Basta el estado de una cuenta para cubrirlo. El PDF del
  estado cerrado de una tarjeta no cubre nada, porque no trae líneas, y la sincronización
  de Interactive Brokers tampoco.
- **`months[].saved`** es lo que llegó como transferencia a las cuentas de ahorro y de
  inversión, menos lo que salió igual: la cuenta que hace el plan en «este mes apartaste»,
  pero sobre todas ellas, así que mover plata de una a otra no suma. Siempre es el mes
  entero hasta hoy, aunque `from` caiga a la mitad: medio mes pasaría por el mes completo.
- **`months[].planned`** es el ahorro del plan del mes (ADR 0005): `null` sin plan y `0` si
  el plan no aparta nada.
- **Un mes se manda** si un estado cubre alguno de sus días o si algo entró o salió de los
  ahorros.
- **`net_worth`** es el patrimonio de Cuentas, sea cual sea el rango. `as_of` es el último
  día del que se supo algo, no hoy. Es `null` si no hay nada que leer o si a una cuenta con
  movimientos le falta el saldo inicial: Cuentas muestra esa suma y avisa que está
  incompleta, pero aquí nadie leería el aviso.

### La clave

- **Una por persona,** y solo lee los totales de esa persona. Empieza con `chns_`.
- **Se crea en Ajustes › Conexiones › Otra app,** se muestra una sola vez y se guarda solo
  su hash. Crear otra apaga la anterior, y ahí mismo se desactiva.
- **No abre nada más.** `auth.Require` no la acepta, así que tampoco sirve para crear otra
  clave, y ninguna otra credencial abre el resumen. La persona nunca entra al contexto de la
  petición, por la misma razón que con la clave de un Atajo.

### Fuera de internet

Traefik manda todo `/api` a la API, así que la ruta quedaría pública. Se cierra en la
propia API: **responde 404 a lo que llega por un proxy** (`httpx.DirectOnly`). Traefik y el
nginx de la web marcan cada petición con `X-Forwarded-*` y quien llama no puede quitar esas
marcas. La otra app llega directo por `dokploy-network`, a `http://chenchen-api:8080`, un
alias que declara `deploy/api.compose.yml`.

Se consideró una regla de Traefik, que viviría fuera del repo y se perdería sin que nada
fallara, y un segundo puerto, que es otro servidor que arrancar y vigilar para una ruta.
Esto es una capa más y no reemplaza la clave: cualquier contenedor de esa red llega a la
ruta, y solo la clave la abre.

## Consecuencias

- Mientras el estado de una cuenta llega y el de otra no, el gasto de esos días está
  incompleto. Se corrige cuando se vuelven a leer.
- Un día sin movimientos entre dos estados que no se solapan puede quedar sin mandarse:
  el período de un estado va de su primera línea a la última.
- Si algún día la API queda detrás de un proxy que no agrega `X-Forwarded-*`, la ruta
  vuelve a ser alcanzable desde afuera y solo la protege la clave.
