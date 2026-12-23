<script lang="ts">
  let { label = "Loading…" }: { label?: string } = $props();
</script>

<div class="morph-wrap" role="status" aria-label={label}>
  <span class="morph-square" aria-hidden="true"></span>
</div>

<style>
  .morph-wrap {
    margin: auto;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: var(--space-4);
    user-select: none;
    -webkit-user-select: none;
  }
  .morph-square {
    width: 24px;
    height: 24px;
    background: var(--accent);
    opacity: 0.72;
    border-radius: 4px;
    animation: wailsail-morph 1.8s ease-in-out infinite;
  }
  @keyframes wailsail-morph {
    0% {
      transform: rotate(0deg) scale(1);
      border-radius: 4px;
    }
    25% {
      transform: rotate(90deg) scale(0.84);
      border-radius: 50%;
    }
    50% {
      transform: rotate(180deg) scale(1);
      border-radius: 6px;
    }
    75% {
      transform: rotate(270deg) scale(0.84);
      border-radius: 50%;
    }
    100% {
      transform: rotate(360deg) scale(1);
      border-radius: 4px;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .morph-square {
      animation: none;
      opacity: 0.5;
    }
  }
</style>
