import { useEffect, useRef } from 'react';
import * as echarts from 'echarts';

export interface ChartSeries {
  name: string;
  color: string;
  data: Array<[string, number]>;
  area?: boolean;
}

interface MetricChartProps {
  title: string;
  unit?: string;
  series: ChartSeries[];
  height?: number;
  yMax?: number;
}

export function MetricChart({ title, unit = '', series, height = 220, yMax }: MetricChartProps) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const chartRef = useRef<echarts.ECharts | null>(null);

  useEffect(() => {
    if (!containerRef.current) return;
    const chart = echarts.init(containerRef.current, undefined, { renderer: 'canvas' });
    chartRef.current = chart;

    const observer = new ResizeObserver(() => {
      chart.resize();
    });
    observer.observe(containerRef.current);

    return () => {
      observer.disconnect();
      chart.dispose();
      chartRef.current = null;
    };
  }, []);

  useEffect(() => {
    const chart = chartRef.current;
    if (!chart) return;

    chart.setOption(
      {
        backgroundColor: 'transparent',
        title: {
          text: title,
          left: 8,
          top: 4,
          textStyle: { color: '#e2e8f0', fontSize: 12, fontWeight: 600 },
        },
        tooltip: {
          trigger: 'axis',
          backgroundColor: '#0f172a',
          borderColor: '#334155',
          textStyle: { color: '#f1f5f9', fontSize: 11 },
        },
        legend: {
          right: 10,
          top: 4,
          textStyle: { color: '#94a3b8', fontSize: 11 },
        },
        grid: { left: 44, right: 16, top: 38, bottom: 26 },
        xAxis: {
          type: 'time',
          axisLine: { lineStyle: { color: '#334155' } },
          axisLabel: { color: '#64748b', fontSize: 10 },
          splitLine: { show: false },
        },
        yAxis: {
          type: 'value',
          min: 0,
          max: yMax,
          axisLabel: {
            color: '#64748b',
            fontSize: 10,
            formatter: unit ? `{value}${unit}` : '{value}',
          },
          splitLine: { lineStyle: { color: '#1e293b', type: 'dashed' } },
        },
        series: series.map((s) => ({
          name: s.name,
          type: 'line',
          smooth: true,
          showSymbol: false,
          data: s.data,
          lineStyle: { width: 2, color: s.color },
          itemStyle: { color: s.color },
          areaStyle: s.area
            ? {
                color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
                  { offset: 0, color: `${s.color}44` },
                  { offset: 1, color: `${s.color}05` },
                ]),
              }
            : undefined,
        })),
      },
      true,
    );
  }, [title, unit, series, yMax]);

  return <div ref={containerRef} style={{ height }} className="w-full" />;
}
