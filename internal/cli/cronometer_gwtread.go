package cli

import (
	"github.com/rsub122/cronometer-pp-cli/internal/cronometer"

	"github.com/spf13/cobra"
)

// gwt read: decode any allow-listed read-only RPC with the generated layouts.
// Hidden; for debugging decoders against live data.
func newGWTReadAnyCmd(flags *rootFlags) *cobra.Command {
	var date, start, end, id string
	var raw bool
	cmd := &cobra.Command{
		Use:    "read <method>",
		Short:  "Decode an allow-listed read-only RPC with the generated type layouts (debugging)",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openCronoSession(flags)
			if err != nil {
				return err
			}
			defer s.save()
			rpc, err := s.c.ReadRPC(args[0], map[string]string{"date": date, "start": start, "end": end, "id": id})
			if err != nil {
				return usageErr(err)
			}
			if dryRunOK(flags) {
				body, err := s.c.RenderRPC(rpc, true)
				if err != nil {
					return err
				}
				return writeDryRun(cmd.OutOrStdout(), flags, "POST /cronometer/app "+body)
			}
			ctx, cancel := boundCtx(cmd.Context(), flags)
			defer cancel()
			v, resp, err := s.c.CallValue(ctx, rpc)
			if raw || (err != nil && resp != nil) {
				out := map[string]any{"strings": resp.Strings, "tokens": resp.Tokens}
				if err != nil {
					out["decode_error"] = err.Error()
				}
				return emitCrono(cmd, flags, out, nil)
			}
			if err != nil {
				return mapCronoErr(err)
			}
			return emitCrono(cmd, flags, map[string]any{"value": v}, nil)
		},
	}
	cmd.Flags().StringVar(&date, "date", "", "YYYY-MM-DD")
	cmd.Flags().StringVar(&start, "start", "", "YYYY-MM-DD")
	cmd.Flags().StringVar(&end, "end", "", "YYYY-MM-DD")
	cmd.Flags().StringVar(&id, "id", "", "numeric id argument")
	cmd.Flags().BoolVar(&raw, "raw", false, "print string table and tokens")
	return annotateRead(cmd)
}

var _ = cronometer.ReadMethods
