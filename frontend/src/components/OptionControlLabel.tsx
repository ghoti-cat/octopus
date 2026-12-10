import type { ReactElement } from 'react';
import Box from '@mui/material/Box';
import FormControlLabel from '@mui/material/FormControlLabel';
import Typography from '@mui/material/Typography';

interface OptionControlLabelProps {
  control: ReactElement;
  title: string;
  description: string;
  value?: string;
}

export function OptionControlLabel({
  control,
  title,
  description,
  value,
}: OptionControlLabelProps) {
  return (
    <FormControlLabel
      value={value}
      sx={{ alignItems: 'flex-start', m: 0 }}
      control={control}
      label={
        <Box>
          <Typography variant="body2" sx={{ fontWeight: 600, lineHeight: 1.35 }}>
            {title}
          </Typography>
          <Typography
            variant="caption"
            color="text.secondary"
            display="block"
            sx={{ mt: 0.25, lineHeight: 1.4 }}
          >
            {description}
          </Typography>
        </Box>
      }
    />
  );
}
