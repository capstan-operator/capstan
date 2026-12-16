# Upgrade log

Each release lists its breaking changes here, oldest release first. Your agent applies every section newer than your starting version.

## Next release

### Duration fields have `format: duration` in the CRD

**Search for:** fields of type `metav1.Duration` or `time.Duration` in your `Spec`.

The generated CRD gains `format: duration` on each of these fields:

```yaml
# before
timeout:
  type: string
# after
timeout:
  type: string
  format: duration
```

The API server now rejects a value that is not a duration, such as `soon`, when you apply the object. Before, it stored the value and the operator failed to read it.

What to do:

1. Run `capstan build` and commit the CRDs and `api/<version>/schema.json`. The breaking-change check accepts the new format.
2. Apply the CRDs again with `kubectl apply --server-side -f deploy/crds`.
3. Look for stored objects that hold an invalid duration. The API server refuses to update them until you fix the value.

`capstan apply` uses the format: it asks a duration as text and refuses `5 minutes`, and accepts `5m`.
