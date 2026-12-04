package cmd

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/ozemin/lazycut/video"
)

var probeCmd = &cobra.Command{
	Use:   "probe [video-file]",
	Short: "Print video properties and exit",
	Args:  validateVideoArg,
	RunE: func(cmd *cobra.Command, args []string) error {
		videoPath, err := filepath.Abs(args[0])
		if err != nil {
			return err
		}

		props, err := video.GetVideoProperties(videoPath)
		if err != nil {
			return fmt.Errorf("failed to get video properties: %w", err)
		}

		fmt.Print(props.Summary(args[0]))
		return nil
	},
}

func init() {
	rootCmd.AddCommand(probeCmd)
}
