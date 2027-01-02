# ADR 0009 — El resumen también dice cuánto queda, qué falta pagar y en qué se fue

- **Estado:** aceptada
- **Fecha:** 2027-01-02
- **Amplía:** ADR 0006, que solo mandaba gasto por día, ahorro y patrimonio

## Contexto

La otra app de la persona muestra su plata al lado de otras cosas. Con lo que manda el ADR
0006 solo puede decir cuánto gastó y cuánto ahorró. Lo que la persona quiere saber ahí es si
puede gastar, qué le falta pagar y en qué se le va, y chenchén ya lo calcula en Plan y en
Gastos.

El ADR 0006 también decía que ningún nombre sale de chenchén. Un pago sin nombre o una
categoría sin nombre no dicen nada, así que esa regla hay que precisarla.

## Decisión

`GET /api/service/summary` agrega tres campos. Los que ya tenía no cambian.

```json
{
  "plan": { "month": "2027-01", "free": 500.00, "spent": 50.00, "left": 450.00, "days_left": 9, "per_day": 50.00 },
  "payments": [{ "name": "Internet", "due": "2027-01-20", "amount": 35.00, "late": false }],
  "categories": [{ "month": "2026-12", "name": "Alimentos", "spend": 50.00, "paid_by_other": 0.00 }]
}
```

- **No dependen de `from` ni de `to`,** igual que `net_worth`: dicen cómo están las cosas
  hoy. `payments` y `categories` siempre son arreglos.
- **`plan`** es lo que dice Plan del mes actual: lo libre, lo que ya salió de ahí y lo que
  queda. `days_left` cuenta hoy. `left` es negativo si se gastó de más, y entonces `per_day`
  es `null`. Todo `plan` es `null` si el mes no tiene plan o si no espera ningún ingreso:
  nada puede quedar libre de un ingreso que nadie escribió.
- **`payments`** son los pagos fijos del plan que aún no salen: los atrasados de este mes y
  los que vencen en los próximos 30 días. Uno atrasado puede estar pagado y que su estado no
  haya llegado, como en Plan. Los estados de las tarjetas no van: pagar la tarjeta es una
  transferencia y el nombre de la tarjeta es el de una cuenta.
- **`categories`** suma lo mismo que Gastos, por categoría principal con sus hijas, de los dos
  últimos meses que algún estado cubre. Un mes sin estados no se manda, aunque tenga compras
  anotadas: el primer día del mes, lo último que se sabe es el mes anterior. `name` es `null`
  para lo que no tiene categoría.

### Qué nombres salen

**Solo los que escribió la persona para ordenarse:** el de una categoría y el de un pago del
plan. Siguen sin salir movimientos, descripciones del banco, comercios, cuentas, tarjetas y
nombres de quien le debe.

## Consecuencias

- La clave de servicio vale más que antes: quien la tenga sabe qué paga la persona y cuándo.
  No cambia cómo se guarda ni por dónde responde, que ya son los del ADR 0006. Ajustes ›
  Conexiones › Otra app lo dice antes de crear una.
- Una clave ya creada también ve lo nuevo. Si la persona no lo quiere, la desactiva.
- Si la persona le pone a un pago el nombre de alguien, ese nombre viaja.
- Quien lee el resumen como antes no nota nada: los campos nuevos se agregan.
